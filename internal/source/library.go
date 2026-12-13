package source

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	vctx "visualizer/internal/context"
	"visualizer/internal/ear"
)

var featStripRegex = regexp.MustCompile(`(?i)\s*[\(\[]?(feat\.?|ft\.?|featuring)\b[^\)\]]*[\)\]]?`)

// AlbumGroup pairs a shared AlbumID with ordered track keys belonging to that release.
type AlbumGroup struct {
	AlbumID     string   `json:"album_id"`
	Album       string   `json:"album"`
	AlbumArtist string   `json:"album_artist"`
	TrackKeys   []string `json:"track_keys"`
}

// LibraryScanner indexes local audio files across root directories, groups albums,
// and matches live GSMTC MediaSnapshot playback back to known local files.
type LibraryScanner struct {
	mu     sync.RWMutex
	tracks []TrackRef
	byPath map[string]int
	byKey  map[string]int
	albums []AlbumGroup
}

// NewLibraryScanner initializes an empty scanner.
func NewLibraryScanner() *LibraryScanner {
	return &LibraryScanner{
		byPath: make(map[string]int),
		byKey:  make(map[string]int),
	}
}

// ScanDirs walks one or more root directories for WAV/FLAC/MP3/OGG/M4A files.
func (s *LibraryScanner) ScanDirs(roots ...string) ([]TrackRef, error) {
	var collected []TrackRef
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if FormatFromPath(path) == FormatUnknown {
				return nil
			}
			ref, _, parseErr := ParseAudioTags(path)
			if parseErr != nil {
				base := filepath.Base(path)
				ref = TrackRef{
					Source:   "local",
					FilePath: path,
					Format:   FormatFromPath(path),
					Title:    strings.TrimSuffix(base, filepath.Ext(base)),
				}
				ref.TrackKey = vctx.NormalizeTrackKey(ref.Artist, ref.Title, 0)
			}
			collected = append(collected, ref)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	groups := groupAlbumTracks(collected)
	keyToAlbum := make(map[string]string, len(collected))
	for _, g := range groups {
		for _, k := range g.TrackKeys {
			keyToAlbum[k] = g.AlbumID
		}
	}
	for i := range collected {
		if aid, ok := keyToAlbum[collected[i].TrackKey]; ok {
			collected[i].AlbumID = aid
		}
	}

	sort.Slice(collected, func(i, j int) bool {
		if collected[i].Album != collected[j].Album {
			return collected[i].Album < collected[j].Album
		}
		if collected[i].TrackNumber != collected[j].TrackNumber {
			return collected[i].TrackNumber < collected[j].TrackNumber
		}
		return collected[i].FilePath < collected[j].FilePath
	})

	s.mu.Lock()
	s.tracks = collected
	s.albums = groups
	s.byPath = make(map[string]int, len(collected))
	s.byKey = make(map[string]int, len(collected))
	for i, tr := range collected {
		s.byPath[filepath.Clean(tr.FilePath)] = i
		s.byKey[tr.TrackKey] = i
	}
	s.mu.Unlock()
	return s.Tracks(), nil
}

// Tracks returns a shallow copy of indexed tracks.
func (s *LibraryScanner) Tracks() []TrackRef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrackRef, len(s.tracks))
	copy(out, s.tracks)
	return out
}

// Albums returns grouped album collections derived from the library.
func (s *LibraryScanner) Albums() []AlbumGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AlbumGroup, len(s.albums))
	copy(out, s.albums)
	return out
}

// MatchSnapshot matches a Windows GSMTC MediaSnapshot against indexed local files so external
// players playing local files upgrade to full pre-decoded known-audio tracking.
func (s *LibraryScanner) MatchSnapshot(snap ear.MediaSnapshot) (*TrackRef, bool) {
	if snap.Title == "" && snap.Artist == "" {
		return nil, false
	}
	snapTitle := normalizeToken(snap.Title)
	snapArtist := normalizeToken(snap.Artist)
	snapAlbum := normalizeToken(snap.Album)

	s.mu.RLock()
	defer s.mu.RUnlock()

	bestIdx := -1
	bestScore := 0
	for i, tr := range s.tracks {
		tTitle := normalizeToken(tr.Title)
		tArtist := normalizeToken(tr.Artist)
		tAlbum := normalizeToken(tr.Album)
		score := 0
		if snapTitle != "" && tTitle == snapTitle {
			score += 5
		} else if snapTitle != "" && (strings.Contains(tTitle, snapTitle) || strings.Contains(snapTitle, tTitle)) {
			score += 2
		}
		if snapArtist != "" && tArtist == snapArtist {
			score += 4
		} else if snapArtist != "" && (strings.Contains(tArtist, snapArtist) || strings.Contains(snapArtist, tArtist)) {
			score += 2
		}
		if snapAlbum != "" && tAlbum == snapAlbum {
			score += 2
		}
		if score > bestScore && score >= 5 {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil, false
	}
	cp := s.tracks[bestIdx]
	return &cp, true
}

// AlbumSiblingsAfter returns tracks following currentKey inside the same album.
func (s *LibraryScanner) AlbumSiblingsAfter(currentKey string, n int) []TrackRef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx, ok := s.byKey[currentKey]
	if !ok {
		return nil
	}
	cur := s.tracks[idx]
	if cur.AlbumID == "" {
		return nil
	}
	var out []TrackRef
	for i := idx + 1; i < len(s.tracks) && len(out) < n; i++ {
		if s.tracks[i].AlbumID == cur.AlbumID {
			out = append(out, s.tracks[i])
		}
	}
	return out
}

// ParseM3U loads an M3U or M3U8 playlist file, resolves relative entries against its directory,
// and enriches existing local files with parsed container metadata.
func ParseM3U(path string) ([]TrackRef, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	baseDir := filepath.Dir(path)
	scanner := bufio.NewScanner(f)
	var tracks []TrackRef
	var pendingTitle, pendingArtist string
	var pendingDur float32

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		line = strings.TrimPrefix(line, "\xEF\xBB\xBF")
		if line == "" || line == "#EXTM3U" {
			continue
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			rest := strings.TrimPrefix(line, "#EXTINF:")
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(rest[:comma]), 32); err == nil && d > 0 {
					pendingDur = float32(d)
				}
				disp := strings.TrimSpace(rest[comma+1:])
				if dash := strings.Index(disp, " - "); dash >= 0 {
					pendingArtist = strings.TrimSpace(disp[:dash])
					pendingTitle = strings.TrimSpace(disp[dash+3:])
				} else {
					pendingTitle = disp
				}
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}

		entryPath := line
		if !filepath.IsAbs(entryPath) && !strings.Contains(entryPath, "://") {
			entryPath = filepath.Join(baseDir, filepath.FromSlash(entryPath))
		}
		var tr TrackRef
		if parsed, _, err := ParseAudioTags(entryPath); err == nil {
			tr = parsed
			tr.Source = "m3u"
		} else {
			tr = TrackRef{
				Source:      "m3u",
				FilePath:    entryPath,
				Format:      FormatFromPath(entryPath),
				Title:       pendingTitle,
				Artist:      pendingArtist,
				DurationSec: pendingDur,
			}
			if tr.Title == "" {
				base := filepath.Base(entryPath)
				tr.Title = strings.TrimSuffix(base, filepath.Ext(base))
			}
			tr.TrackKey = vctx.NormalizeTrackKey(tr.Artist, tr.Title, int(math.Round(float64(tr.DurationSec))))
		}
		if tr.Title == "" {
			tr.Title = pendingTitle
		}
		if tr.Artist == "" {
			tr.Artist = pendingArtist
		}
		if tr.DurationSec == 0 && pendingDur > 0 {
			tr.DurationSec = pendingDur
		}
		tracks = append(tracks, tr)
		pendingTitle, pendingArtist, pendingDur = "", "", 0
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return tracks, nil
}

// LocalQueueProvider serves upcoming tracks from an in-memory ordered playlist.
type LocalQueueProvider struct {
	mu      sync.RWMutex
	tracks  []TrackRef
	cursor  int
	changes chan struct{}
}

// NewLocalQueueProvider wraps a slice of TrackRef as a live QueueProvider.
func NewLocalQueueProvider(tracks []TrackRef) *LocalQueueProvider {
	cp := make([]TrackRef, len(tracks))
	copy(cp, tracks)
	return &LocalQueueProvider{
		tracks:  cp,
		changes: make(chan struct{}, 1),
	}
}

// SetCurrentIndex sets the active playing track index and notifies subscribers.
func (q *LocalQueueProvider) SetCurrentIndex(idx int) {
	q.mu.Lock()
	if idx < 0 {
		idx = 0
	}
	q.cursor = idx
	q.mu.Unlock()
	q.notify()
}

// ReplaceQueue replaces the playlist contents cleanly and emits a change signal.
func (q *LocalQueueProvider) ReplaceQueue(tracks []TrackRef) {
	cp := make([]TrackRef, len(tracks))
	copy(cp, tracks)
	q.mu.Lock()
	q.tracks = cp
	if q.cursor >= len(q.tracks) {
		q.cursor = 0
	}
	q.mu.Unlock()
	q.notify()
}

// Upcoming returns the next n tracks strictly after the current cursor.
func (q *LocalQueueProvider) Upcoming(_ context.Context, n int) ([]TrackRef, error) {
	if n <= 0 {
		return nil, nil
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	start := q.cursor + 1
	if start >= len(q.tracks) {
		return nil, nil
	}
	end := start + n
	if end > len(q.tracks) {
		end = len(q.tracks)
	}
	out := make([]TrackRef, end-start)
	copy(out, q.tracks[start:end])
	return out, nil
}

// Changes returns a notification channel signaled when the queue changes.
func (q *LocalQueueProvider) Changes() <-chan struct{} {
	return q.changes
}

func (q *LocalQueueProvider) notify() {
	select {
	case q.changes <- struct{}{}:
	default:
	}
}

func groupAlbumTracks(tracks []TrackRef) []AlbumGroup {
	grouped := make(map[string][]TrackRef)
	order := make([]string, 0)
	for _, tr := range tracks {
		if normalizeToken(tr.Album) == "" {
			continue
		}
		aa := tr.AlbumArtist
		if aa == "" {
			aa = tr.Artist
		}
		albKey := vctx.NormalizeAlbumKey(aa, tr.Album)
		sum := sha1.Sum([]byte(albKey))
		id := "alb_" + hex.EncodeToString(sum[:8])
		if _, exists := grouped[id]; !exists {
			order = append(order, id)
		}
		grouped[id] = append(grouped[id], tr)
	}
	sort.Strings(order)
	out := make([]AlbumGroup, 0, len(order))
	for _, id := range order {
		items := grouped[id]
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].DiscNumber != items[j].DiscNumber {
				return items[i].DiscNumber < items[j].DiscNumber
			}
			if items[i].TrackNumber != items[j].TrackNumber {
				return items[i].TrackNumber < items[j].TrackNumber
			}
			return items[i].Title < items[j].Title
		})
		keys := make([]string, 0, len(items))
		for _, it := range items {
			keys = append(keys, it.TrackKey)
		}
		rep := items[0]
		aa := rep.AlbumArtist
		if aa == "" {
			aa = rep.Artist
		}
		out = append(out, AlbumGroup{
			AlbumID:     id,
			Album:       rep.Album,
			AlbumArtist: aa,
			TrackKeys:   keys,
		})
	}
	return out
}

func normalizeToken(s string) string {
	s = strings.ToLower(s)
	for _, noise := range []string{"(official video)", "(official audio)", "(lyric video)", "[official video]", "[official audio]"} {
		s = strings.ReplaceAll(s, noise, " ")
	}
	s = featStripRegex.ReplaceAllString(s, " ")
	var b strings.Builder
	lastSpace := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}
