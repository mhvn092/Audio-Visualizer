package context

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// NormalizeTrackKey builds a canonical key for deduplication across library, GSMTC, and Song Memory:
// normalized "artist|title|durationSec" (or 0 when unknown).
func NormalizeTrackKey(artist, title string, durationSec int) string {
	return fmt.Sprintf("%s|%s|%d", cleanMetaString(artist), cleanMetaString(title), durationSec)
}

// NormalizeAlbumKey groups tracks from the same release for Show Bible coherence.
func NormalizeAlbumKey(artist, album string) string {
	a := cleanMetaString(artist)
	al := cleanMetaString(album)
	if al == "" {
		return a
	}
	return a + "|" + al
}

func cleanMetaString(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	// Strip common "(Official Video)" / "(Lyric Video)" noise so GSMTC matches local tags
	for _, tag := range []string{"(official video)", "(official audio)", "(lyric video)", "[official video]", "[official audio]"} {
		s = strings.ReplaceAll(s, tag, "")
	}
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// NormalizeTags deduplicates and canonicalizes raw genre/style strings.
func NormalizeTags(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		c := strings.TrimSpace(strings.ToLower(t))
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out
}

// FetchMusicBrainzTags queries MusicBrainz recording search (best-effort, non-blocking offline).
func FetchMusicBrainzTags(ctx context.Context, artist, title string) ([]string, error) {
	if strings.TrimSpace(artist) == "" || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	q := fmt.Sprintf(`recording:"%s" AND artist:"%s"`, title, artist)
	u := "https://musicbrainz.org/ws/2/recording?fmt=json&limit=1&query=" + url.QueryEscape(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ColossusVisualizer/2.1 (personal-use)")
	cli := &http.Client{Timeout: 4 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("musicbrainz http %d", resp.StatusCode)
	}
	var data struct {
		Recordings []struct {
			Tags []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"tags"`
		} `json:"recordings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	if len(data.Recordings) == 0 {
		return nil, nil
	}
	var tags []string
	for _, tg := range data.Recordings[0].Tags {
		if tg.Count >= 0 {
			tags = append(tags, tg.Name)
		}
	}
	return NormalizeTags(tags), nil
}
