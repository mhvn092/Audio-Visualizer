package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	vctx "visualizer/internal/context"
	"visualizer/internal/ear"
)

const defaultSpotifyBaseURL = "https://api.spotify.com"

// TokenProvider supplies an OAuth bearer token for Spotify Web API requests.
type TokenProvider interface {
	AccessToken(ctx context.Context) (string, error)
}

// StaticTokenProvider wraps a fixed bearer token (useful for config or tests).
type StaticTokenProvider struct {
	Token string
}

// AccessToken returns the stored token or an error when empty.
func (s StaticTokenProvider) AccessToken(_ context.Context) (string, error) {
	if strings.TrimSpace(s.Token) == "" {
		return "", errors.New("spotify access token not configured")
	}
	return s.Token, nil
}

// SpotifyQueueProvider polls Spotify's `/v1/me/player/queue` endpoint cleanly
// (never touching deprecated `/v1/audio-features` or `/v1/audio-analysis`).
type SpotifyQueueProvider struct {
	BaseURL      string
	HTTPClient   *http.Client
	Tokens       TokenProvider
	PollInterval time.Duration

	mu      sync.RWMutex
	lastSig string
	cached  []TrackRef
	current *TrackRef
	changes chan struct{}
}

// NewSpotifyQueueProvider builds a Spotify queue client with sane timeouts.
func NewSpotifyQueueProvider(tokens TokenProvider) *SpotifyQueueProvider {
	return &SpotifyQueueProvider{
		BaseURL: defaultSpotifyBaseURL,
		HTTPClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		Tokens:       tokens,
		PollInterval: 5 * time.Second,
		changes:      make(chan struct{}, 1),
	}
}

// Current returns the currently playing Spotify track captured by the latest poll, if any.
func (p *SpotifyQueueProvider) Current() *TrackRef {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.current == nil {
		return nil
	}
	cp := *p.current
	return &cp
}

// PollOnce queries `/v1/me/player/queue`, updates cached upcoming tracks, and signals
// Changes() whenever the active/queued track key sequence changes.
func (p *SpotifyQueueProvider) PollOnce(ctx context.Context) ([]TrackRef, error) {
	if p.Tokens == nil {
		return nil, errors.New("no token provider configured")
	}
	tok, err := p.Tokens.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = defaultSpotifyBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/me/player/queue", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		p.updateState(nil, nil)
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("spotify queue HTTP %d", resp.StatusCode)
	}

	var payload struct {
		CurrentlyPlaying *spotifyTrackJSON  `json:"currently_playing"`
		Queue            []spotifyTrackJSON `json:"queue"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&payload); err != nil {
		return nil, err
	}

	var cur *TrackRef
	if payload.CurrentlyPlaying != nil {
		tr := payload.CurrentlyPlaying.toTrackRef()
		cur = &tr
	}
	queue := make([]TrackRef, 0, len(payload.Queue))
	for _, item := range payload.Queue {
		queue = append(queue, item.toTrackRef())
	}
	p.updateState(cur, queue)
	return queue, nil
}

// StartPolling runs PollOnce periodically until ctx is cancelled.
func (p *SpotifyQueueProvider) StartPolling(ctx context.Context) {
	interval := p.PollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		_, _ = p.PollOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = p.PollOnce(ctx)
			}
		}
	}()
}

// Upcoming fetches the upcoming queue (using cached poll state or an immediate poll).
func (p *SpotifyQueueProvider) Upcoming(ctx context.Context, n int) ([]TrackRef, error) {
	if n <= 0 {
		return nil, nil
	}
	q, err := p.PollOnce(ctx)
	if err != nil {
		return nil, err
	}
	if len(q) > n {
		q = q[:n]
	}
	return q, nil
}

// Changes returns a notification channel signaled whenever current/queue order changes.
func (p *SpotifyQueueProvider) Changes() <-chan struct{} {
	return p.changes
}

func (p *SpotifyQueueProvider) updateState(cur *TrackRef, queue []TrackRef) {
	var sig strings.Builder
	if cur != nil {
		sig.WriteString(cur.TrackKey)
	}
	for _, tr := range queue {
		sig.WriteByte('|')
		sig.WriteString(tr.TrackKey)
	}
	nextSig := sig.String()

	p.mu.Lock()
	changed := nextSig != p.lastSig
	p.lastSig = nextSig
	p.current = cur
	p.cached = make([]TrackRef, len(queue))
	copy(p.cached, queue)
	p.mu.Unlock()

	if changed {
		select {
		case p.changes <- struct{}{}:
		default:
		}
	}
}

type spotifyTrackJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	DurationMs int    `json:"duration_ms"`
	Artists    []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name   string `json:"name"`
		Images []struct {
			URL string `json:"url"`
		} `json:"images"`
	} `json:"album"`
}

func (s spotifyTrackJSON) toTrackRef() TrackRef {
	artist := ""
	if len(s.Artists) > 0 {
		names := make([]string, 0, len(s.Artists))
		for _, a := range s.Artists {
			if a.Name != "" {
				names = append(names, a.Name)
			}
		}
		artist = strings.Join(names, ", ")
	}
	dur := float32(s.DurationMs) / 1000.0
	var artURL string
	if len(s.Album.Images) > 0 {
		artURL = s.Album.Images[0].URL
	}
	return TrackRef{
		TrackKey:    vctx.NormalizeTrackKey(artist, s.Name, int(math.Round(float64(dur)))),
		Source:      "spotify",
		SpotifyID:   s.ID,
		Title:       s.Name,
		Artist:      artist,
		Album:       s.Album.Name,
		DurationSec: dur,
		ArtworkURL:  artURL,
	}
}

// OfflineQueueFallback synthesizes upcoming tracks from the current GSMTC snapshot matched
// against a LibraryScanner's same-album siblings when Spotify/local queue is unavailable.
type OfflineQueueFallback struct {
	Scanner *LibraryScanner
	GetSnap func() ear.MediaSnapshot
	changes chan struct{}
}

// NewOfflineQueueFallback wires GSMTC now-playing + LibraryScanner sibling lookup.
func NewOfflineQueueFallback(scanner *LibraryScanner, getSnap func() ear.MediaSnapshot) *OfflineQueueFallback {
	return &OfflineQueueFallback{
		Scanner: scanner,
		GetSnap: getSnap,
		changes: make(chan struct{}, 1),
	}
}

// Upcoming resolves the active GSMTC track in the local library and returns following album tracks.
func (f *OfflineQueueFallback) Upcoming(_ context.Context, n int) ([]TrackRef, error) {
	if f.Scanner == nil || f.GetSnap == nil || n <= 0 {
		return nil, nil
	}
	snap := f.GetSnap()
	cur, ok := f.Scanner.MatchSnapshot(snap)
	if !ok {
		return nil, nil
	}
	return f.Scanner.AlbumSiblingsAfter(cur.TrackKey, n), nil
}

// Changes exposes the change signal channel.
func (f *OfflineQueueFallback) Changes() <-chan struct{} {
	return f.changes
}
