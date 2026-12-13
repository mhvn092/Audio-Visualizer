package source

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"visualizer/internal/ear"
)

func buildTestFLAC(artist, title, album string, sr, totalSamples uint32) []byte {
	var b bytes.Buffer
	b.WriteString("fLaC")

	// STREAMINFO (type 0, 34 bytes)
	b.WriteByte(0x00)
	b.Write([]byte{0x00, 0x00, 0x22})
	si := make([]byte, 34)
	si[10] = byte(sr >> 12)
	si[11] = byte(sr >> 4)
	si[12] = byte((sr & 0x0f) << 4)
	si[13] = byte((totalSamples >> 32) & 0x0f)
	si[14] = byte(totalSamples >> 24)
	si[15] = byte(totalSamples >> 16)
	si[16] = byte(totalSamples >> 8)
	si[17] = byte(totalSamples)
	b.Write(si)

	// VORBIS_COMMENT (type 4, last block 0x84)
	var vc bytes.Buffer
	writeLE32 := func(dst *bytes.Buffer, v uint32) {
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], v)
		dst.Write(tmp[:])
	}
	writeLE32(&vc, 4)
	vc.WriteString("test")
	comments := []string{
		"TITLE=" + title,
		"ARTIST=" + artist,
		"ALBUM=" + album,
		"TRACKNUMBER=2/10",
		"GENRE=Electronic",
	}
	writeLE32(&vc, uint32(len(comments)))
	for _, c := range comments {
		writeLE32(&vc, uint32(len(c)))
		vc.WriteString(c)
	}
	b.WriteByte(0x84)
	vcLen := vc.Len()
	b.Write([]byte{byte(vcLen >> 16), byte(vcLen >> 8), byte(vcLen)})
	b.Write(vc.Bytes())
	return b.Bytes()
}

func buildTestID3MP3(artist, title, album string, art []byte) []byte {
	var frames bytes.Buffer
	writeFrame := func(id string, body []byte) {
		frames.WriteString(id)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(body)))
		frames.Write(sz[:])
		frames.Write([]byte{0, 0})
		frames.Write(body)
	}
	textBody := func(s string) []byte {
		return append([]byte{3}, []byte(s)...)
	}
	writeFrame("TIT2", textBody(title))
	writeFrame("TPE1", textBody(artist))
	writeFrame("TALB", textBody(album))
	writeFrame("TRCK", textBody("3/12"))
	writeFrame("TLEN", textBody("200000"))

	var apic bytes.Buffer
	apic.WriteByte(0)
	apic.WriteString("image/png")
	apic.WriteByte(0)
	apic.WriteByte(3)
	apic.WriteByte(0)
	apic.Write(art)
	writeFrame("APIC", apic.Bytes())

	var out bytes.Buffer
	out.WriteString("ID3")
	out.Write([]byte{3, 0, 0})
	n := frames.Len()
	out.Write([]byte{
		byte((n >> 21) & 0x7f),
		byte((n >> 14) & 0x7f),
		byte((n >> 7) & 0x7f),
		byte(n & 0x7f),
	})
	out.Write(frames.Bytes())
	out.Write([]byte{0xff, 0xfb, 0x90, 0x00})
	return out.Bytes()
}

func TestParseAudioTagsFLACAndMP3AndM3UAndLibrary(t *testing.T) {
	tmp := t.TempDir()

	flacPath := filepath.Join(tmp, "02_radiate.flac")
	if err := os.WriteFile(flacPath, buildTestFLAC("KSHMR", "Radiate", "Harmonica Andromeda", 44100, 44100*180), 0o644); err != nil {
		t.Fatal(err)
	}
	mp3Path := filepath.Join(tmp, "03_starlight.mp3")
	fakePNG := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	if err := os.WriteFile(mp3Path, buildTestID3MP3("KSHMR", "Starlight", "Harmonica Andromeda", fakePNG), 0o644); err != nil {
		t.Fatal(err)
	}

	refFlac, _, err := ParseAudioTags(flacPath)
	if err != nil {
		t.Fatalf("ParseAudioTags(flac): %v", err)
	}
	if refFlac.Title != "Radiate" || refFlac.Artist != "KSHMR" || refFlac.TrackNumber != 2 || refFlac.DurationSec < 179 || refFlac.DurationSec > 181 {
		t.Fatalf("unexpected flac metadata: %+v", refFlac)
	}

	refMP3, coverMP3, err := ParseAudioTags(mp3Path)
	if err != nil {
		t.Fatalf("ParseAudioTags(mp3): %v", err)
	}
	if refMP3.Title != "Starlight" || refMP3.TrackNumber != 3 || !refMP3.HasEmbeddedArt || !bytes.Equal(coverMP3, fakePNG) {
		t.Fatalf("unexpected mp3 metadata/cover: %+v len=%d", refMP3, len(coverMP3))
	}

	// Test M3U8 playlist loading + relative paths.
	m3uPath := filepath.Join(tmp, "set.m3u8")
	m3uContent := "#EXTM3U\n#EXTINF:180,KSHMR - Radiate\n02_radiate.flac\n#EXTINF:200,KSHMR - Starlight\n03_starlight.mp3\n"
	if err := os.WriteFile(m3uPath, []byte(m3uContent), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := ParseM3U(m3uPath)
	if err != nil || len(list) != 2 {
		t.Fatalf("ParseM3U failed: len=%d err=%v", len(list), err)
	}

	// Test LibraryScanner + GSMTC matching + album sibling queue fallback.
	scanner := NewLibraryScanner()
	tracks, err := scanner.ScanDirs(tmp)
	if err != nil || len(tracks) != 2 {
		t.Fatalf("ScanDirs failed: len=%d err=%v", len(tracks), err)
	}
	matched, ok := scanner.MatchSnapshot(ear.MediaSnapshot{Artist: "KSHMR", Title: "Radiate", Album: "Harmonica Andromeda"})
	if !ok || matched.FilePath != flacPath {
		t.Fatalf("MatchSnapshot failed: ok=%v matched=%+v", ok, matched)
	}

	fallback := NewOfflineQueueFallback(scanner, func() ear.MediaSnapshot {
		return ear.MediaSnapshot{Artist: "KSHMR", Title: "Radiate", Album: "Harmonica Andromeda"}
	})
	next, err := fallback.Upcoming(context.Background(), 3)
	if err != nil || len(next) != 1 || next[0].Title != "Starlight" {
		t.Fatalf("expected album sibling Starlight next, got %+v err=%v", next, err)
	}
}

func TestSpotifyQueueProviderPollingAndChanges(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/me/player/queue" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"currently_playing": {"id":"cur1","name":"Chasing Paradise","duration_ms":210000,"artists":[{"name":"Kygo"}]},
			"queue": [
				{"id":"q1","name":"Love Me Now","duration_ms":195000,"artists":[{"name":"Kygo"}]},
				{"id":"q2","name":"Ágætis byrjun","duration_ms":435000,"artists":[{"name":"Sigur Rós"}]}
			]
		}`))
	}))
	defer srv.Close()

	p := NewSpotifyQueueProvider(StaticTokenProvider{Token: "tok-123"})
	p.BaseURL = srv.URL
	upcoming, err := p.Upcoming(context.Background(), 2)
	if err != nil {
		t.Fatalf("Spotify Upcoming: %v", err)
	}
	if len(upcoming) != 2 || upcoming[0].Title != "Love Me Now" || upcoming[1].Artist != "Sigur Rós" {
		t.Fatalf("unexpected queue: %+v", upcoming)
	}
	select {
	case <-p.Changes():
	default:
		t.Fatalf("expected initial queue change signal")
	}
	if calls != 1 || p.Current() == nil || p.Current().SpotifyID != "cur1" {
		t.Fatalf("unexpected current track state: calls=%d cur=%+v", calls, p.Current())
	}
}
