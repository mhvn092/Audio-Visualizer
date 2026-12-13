package ear

import (
	"hash/fnv"
	"log"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

type TrackMetadata struct {
	Title       string
	Artist      string
	Album       string
	FullTrack   string
	IsPlaying   bool
	Position    time.Duration
	LastUpdated time.Time
	Seed        uint32
	HueOffset   float32
	Speed       float32
	GeoMode     int
}

type MetadataReader struct {
	currentTrack  atomic.Pointer[TrackMetadata]
	onTrackChange func(track TrackMetadata)
	stopChan      chan struct{}
}

func NewMetadataReader(onTrackChange func(track TrackMetadata)) *MetadataReader {
	mr := &MetadataReader{
		onTrackChange: onTrackChange,
		stopChan:      make(chan struct{}),
	}
	initial := &TrackMetadata{
		Speed:     1.0,
		HueOffset: 0.6,
		GeoMode:   0,
		IsPlaying: true,
	}
	mr.currentTrack.Store(initial)
	return mr
}

func (mr *MetadataReader) GetCurrent() TrackMetadata {
	if p := mr.currentTrack.Load(); p != nil {
		return *p
	}
	return TrackMetadata{Speed: 1.0}
}

func (mr *MetadataReader) Start() {
	go func() {
		winrt, err := NewWinRTMediaReader()
		useWinRT := (err == nil && winrt != nil)
		if useWinRT {
			defer winrt.Close()
		} else {
			log.Printf("WinRT media control unavailable (%v), falling back to PowerShell", err)
		}

		pollInterval := 200 * time.Millisecond
		if !useWinRT {
			pollInterval = 10 * time.Second
		}

		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()

		var lastTrackName string
		var lastPSCheck time.Time

		check := func() {
			var title, artist, album string
			var isPlaying bool
			var pos time.Duration
			var lastUpdated time.Time

			if useWinRT {
				snap, err := winrt.QueryCurrentSession()
				if err == nil && snap != nil && snap.Title != "" {
					title = snap.Title
					artist = snap.Artist
					album = snap.Album
					isPlaying = snap.IsPlaying
					pos = snap.Position
					lastUpdated = snap.LastUpdated
				} else {
					// Fall back to PowerShell (WMP Legacy, Spotify, YouTube tabs) when GSMTC has no music session
					if time.Since(lastPSCheck) >= 3*time.Second {
						title, artist = queryPowershellMedia()
						lastPSCheck = time.Now()
					} else {
						return
					}
				}
			} else {
				if time.Since(lastPSCheck) >= 3*time.Second {
					title, artist = queryPowershellMedia()
					lastPSCheck = time.Now()
				} else {
					return
				}
			}

			fullTrack := title
			if IsLikelyVideoMedia(title, artist, album, "") {
				title, artist, album = "", "", ""
				fullTrack = ""
			}
			if artist != "" {
				if fullTrack != "" {
					fullTrack += " - " + artist
				} else {
					fullTrack = artist
				}
			}

			// If title changed or play state changed, update
			curr := mr.GetCurrent()
			if fullTrack == lastTrackName && curr.IsPlaying == isPlaying {
				// Just update position if needed
				if pos > 0 {
					updated := curr
					updated.Position = pos
					updated.LastUpdated = lastUpdated
					mr.currentTrack.Store(&updated)
				}
				return
			}

			lastTrackName = fullTrack

			h := fnv.New32a()
			h.Write([]byte(fullTrack))
			seed := h.Sum32()

			hue := float32(seed%360) / 360.0
			speed := 0.8 + float32((seed>>4)%40)/100.0
			geoMode := int((seed >> 8) % 4)

			meta := TrackMetadata{
				Title:       title,
				Artist:      artist,
				Album:       album,
				FullTrack:   fullTrack,
				IsPlaying:   isPlaying,
				Position:    pos,
				LastUpdated: lastUpdated,
				Seed:        seed,
				HueOffset:   hue,
				Speed:       speed,
				GeoMode:     geoMode,
			}

			mr.currentTrack.Store(&meta)

			if mr.onTrackChange != nil {
				mr.onTrackChange(meta)
			}
		}

		check()

		for {
			select {
			case <-mr.stopChan:
				return
			case <-ticker.C:
				check()
			}
		}
	}()
}

func queryPowershellMedia() (string, string) {
	cmd := exec.Command("powershell", "-ExecutionPolicy", "Bypass", "-File", "scripts/get_media.ps1")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return "", ""
	}

	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return "", ""
	}

	parts := strings.SplitN(raw, "|", 2)
	title := parts[0]
	artist := ""
	if len(parts) > 1 {
		artist = parts[1]
	}
	return title, artist
}

func (mr *MetadataReader) Stop() {
	close(mr.stopChan)
}
