package ear

import (
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/media/control"
)

// WinRTMediaReader queries Windows System Media Transport Controls directly via pure Go WinRT COM
type WinRTMediaReader struct {
	manager *control.GlobalSystemMediaTransportControlsSessionManager
}

// NewWinRTMediaReader creates and initializes a WinRT media session reader
func NewWinRTMediaReader() (*WinRTMediaReader, error) {
	if err := ole.RoInitialize(1); err != nil {
		// RoInitialize can return S_FALSE or RPC_E_CHANGED_MODE if already initialized; continue if so
		oleErr, ok := err.(*ole.OleError)
		if ok && oleErr.Code() != 0x00000001 && oleErr.Code() != 0x80010106 {
			return nil, err
		}
	}

	asyncOp, err := control.GlobalSystemMediaTransportControlsSessionManagerRequestAsync()
	if err != nil {
		return nil, err
	}
	defer asyncOp.Release()

	resPtr, err := awaitWinRTAsync(asyncOp, 2*time.Second)
	if err != nil {
		return nil, err
	}

	mgr := (*control.GlobalSystemMediaTransportControlsSessionManager)(resPtr)
	return &WinRTMediaReader{manager: mgr}, nil
}

// Close releases the WinRT SessionManager
func (r *WinRTMediaReader) Close() {
	if r.manager != nil {
		r.manager.Release()
		r.manager = nil
	}
}

// MediaSnapshot contains media info retrieved from the active session
type MediaSnapshot struct {
	Title       string
	Artist      string
	Album       string
	SourceApp   string
	IsPlaying   bool
	Position    time.Duration
	LastUpdated time.Time
}

// IsLikelyVideoMedia filters out movies, TV episodes, and dedicated video players from GSMTC
// so the music visualizer does not attach to films or video streams.
func IsLikelyVideoMedia(title, artist, album, sourceApp string) bool {
	app := strings.ToLower(strings.TrimSpace(sourceApp))
	videoApps := []string{
		"mpc-hc", "mpc-be", "potplayer", "mpv", "zunevideo", "microsoft.zunevideo",
		"plex", "kodi", "netflix", "primevideo", "disney", "kmplayer", "gom",
	}
	for _, va := range videoApps {
		if strings.Contains(app, va) {
			return true
		}
	}

	combined := strings.ToLower(strings.Join([]string{title, artist, album}, " "))
	videoExts := []string{".mkv", ".mp4", ".avi", ".mov", ".wmv", ".m4v", ".webm", ".flv", ".ts", ".m2ts", "_mkv", "_mp4"}
	for _, ext := range videoExts {
		if strings.Contains(combined, ext) {
			return true
		}
	}
	ripTokens := []string{
		"brrip", "bdrip", "bluray", "blu-ray", "webrip", "web-dl", "hdrip", "dvdrip",
		"mkvcage", "yify", "yts", "rarbg", "x264", "x265", "h264", "h265",
		"720p", "1080p", "2160p", "4krip", "10bit.", "remux",
	}
	for _, tok := range ripTokens {
		if strings.Contains(combined, tok) {
			return true
		}
	}
	if strings.Contains(app, "vlc") && (artist == "" || strings.Contains(combined, "p ")) {
		return true
	}
	return false
}

// QueryCurrentSession queries GSMTC music sessions, skipping video players/movies and preferring active playback.
func (r *WinRTMediaReader) QueryCurrentSession() (*MediaSnapshot, error) {
	if r.manager == nil {
		return nil, ole.NewError(ole.E_FAIL)
	}

	var bestPlaying *MediaSnapshot
	var bestPaused *MediaSnapshot

	if sessions, err := r.manager.GetSessions(); err == nil && sessions != nil {
		defer sessions.Release()
		if cnt, gerr := sessions.GetSize(); gerr == nil {
			for i := uint32(0); i < cnt; i++ {
				ptr, aerr := sessions.GetAt(i)
				if aerr != nil || ptr == nil {
					continue
				}
				sess := (*control.GlobalSystemMediaTransportControlsSession)(ptr)
				snap := readSessionSnapshot(sess)
				sess.Release()
				if snap == nil || IsLikelyVideoMedia(snap.Title, snap.Artist, snap.Album, snap.SourceApp) {
					continue
				}
				if snap.IsPlaying && bestPlaying == nil {
					bestPlaying = snap
				} else if bestPaused == nil {
					bestPaused = snap
				}
			}
		}
	}
	if bestPlaying != nil {
		return bestPlaying, nil
	}
	if bestPaused != nil {
		return bestPaused, nil
	}

	session, err := r.manager.GetCurrentSession()
	if err != nil || session == nil {
		return nil, nil
	}
	defer session.Release()
	snap := readSessionSnapshot(session)
	if snap == nil || IsLikelyVideoMedia(snap.Title, snap.Artist, snap.Album, snap.SourceApp) {
		return nil, nil
	}
	return snap, nil
}

func readSessionSnapshot(session *control.GlobalSystemMediaTransportControlsSession) *MediaSnapshot {
	if session == nil {
		return nil
	}
	snap := &MediaSnapshot{
		LastUpdated: time.Now(),
	}
	if app, err := session.GetSourceAppUserModelId(); err == nil {
		snap.SourceApp = app
	}

	if playbackInfo, err := session.GetPlaybackInfo(); err == nil && playbackInfo != nil {
		defer playbackInfo.Release()
		if status, serr := playbackInfo.GetPlaybackStatus(); serr == nil {
			snap.IsPlaying = (status == 4)
		}
	}

	if timelineProps, err := session.GetTimelineProperties(); err == nil && timelineProps != nil {
		defer timelineProps.Release()
		vtbl := (*[9]uintptr)(unsafe.Pointer(timelineProps.RawVTable))
		var timeSpan int64
		hr, _, _ := syscall.SyscallN(vtbl[7], uintptr(unsafe.Pointer(timelineProps)), uintptr(unsafe.Pointer(&timeSpan)))
		if hr == 0 && timeSpan > 0 {
			snap.Position = time.Duration(timeSpan * 100)
		}
	}

	if mediaPropsOp, err := session.TryGetMediaPropertiesAsync(); err == nil && mediaPropsOp != nil {
		defer mediaPropsOp.Release()
		if propsPtr, aerr := awaitWinRTAsync(mediaPropsOp, 350*time.Millisecond); aerr == nil && propsPtr != nil {
			props := (*control.GlobalSystemMediaTransportControlsSessionMediaProperties)(propsPtr)
			defer props.Release()
			if t, err := props.GetTitle(); err == nil {
				snap.Title = t
			}
			if a, err := props.GetArtist(); err == nil {
				snap.Artist = a
			}
			if al, err := props.GetAlbumTitle(); err == nil {
				snap.Album = al
			}
		}
	}

	return snap
}

// awaitWinRTAsync polls IAsyncInfo completion status and retrieves the result pointer
func awaitWinRTAsync(asyncOp *foundation.IAsyncOperation, timeout time.Duration) (unsafe.Pointer, error) {
	guidAsyncInfo := ole.NewGUID("00000036-0000-0000-C000-000000000046")
	var asyncInfo *ole.IInspectable
	hr, _, _ := syscall.SyscallN(
		(*(*[3]uintptr)(unsafe.Pointer(asyncOp.RawVTable)))[0], // QueryInterface
		uintptr(unsafe.Pointer(asyncOp)),
		uintptr(unsafe.Pointer(guidAsyncInfo)),
		uintptr(unsafe.Pointer(&asyncInfo)),
	)
	if hr != 0 {
		return nil, ole.NewError(hr)
	}
	defer asyncInfo.Release()

	vtblInfo := (*[11]uintptr)(unsafe.Pointer(asyncInfo.RawVTable))
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		var status uint32
		hr, _, _ := syscall.SyscallN(vtblInfo[7], uintptr(unsafe.Pointer(asyncInfo)), uintptr(unsafe.Pointer(&status)))
		if hr == 0 && status == 1 { // AsyncStatus.Completed = 1
			var resPtr unsafe.Pointer
			vtblOp := (*[9]uintptr)(unsafe.Pointer(asyncOp.RawVTable))
			hr, _, _ = syscall.SyscallN(vtblOp[8], uintptr(unsafe.Pointer(asyncOp)), uintptr(unsafe.Pointer(&resPtr)))
			if hr != 0 {
				return nil, ole.NewError(hr)
			}
			return resPtr, nil
		}
		time.Sleep(5 * time.Millisecond)
	}

	return nil, ole.NewError(ole.E_FAIL)
}
