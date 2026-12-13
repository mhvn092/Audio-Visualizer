package source

import (
	"context"
	"path/filepath"
	"strings"
)

// AudioFormat identifies supported container/codec formats for local files.
type AudioFormat string

const (
	FormatUnknown AudioFormat = ""
	FormatWAV     AudioFormat = "wav"
	FormatFLAC    AudioFormat = "flac"
	FormatMP3     AudioFormat = "mp3"
	FormatOGG     AudioFormat = "ogg"
	FormatM4A     AudioFormat = "m4a"
)

// FormatFromPath returns the normalized AudioFormat for a file extension.
func FormatFromPath(path string) AudioFormat {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".wave":
		return FormatWAV
	case ".flac":
		return FormatFLAC
	case ".mp3":
		return FormatMP3
	case ".ogg", ".oga":
		return FormatOGG
	case ".m4a", ".mp4", ".aac":
		return FormatM4A
	default:
		return FormatUnknown
	}
}

// TrackRef identifies an upcoming or playing track from any music source.
type TrackRef struct {
	TrackKey       string      `json:"track_key"`
	Source         string      `json:"source"` // "local", "m3u", "spotify", "gsmtc"
	FilePath       string      `json:"file_path,omitempty"`
	Format         AudioFormat `json:"format,omitempty"`
	SpotifyID      string      `json:"spotify_id,omitempty"`
	AlbumID        string      `json:"album_id,omitempty"`
	Title          string      `json:"title"`
	Artist         string      `json:"artist"`
	AlbumArtist    string      `json:"album_artist,omitempty"`
	Album          string      `json:"album,omitempty"`
	Genres         []string    `json:"genres,omitempty"`
	TrackNumber    int         `json:"track_number,omitempty"`
	DiscNumber     int         `json:"disc_number,omitempty"`
	DurationSec    float32     `json:"duration_sec,omitempty"`
	HasEmbeddedArt bool        `json:"has_embedded_art,omitempty"`
	ArtworkURL     string      `json:"artwork_url,omitempty"`
}

// QueueProvider exposes upcoming tracks and change notifications for pre-listening.
type QueueProvider interface {
	Upcoming(ctx context.Context, n int) ([]TrackRef, error)
	Changes() <-chan struct{}
}
