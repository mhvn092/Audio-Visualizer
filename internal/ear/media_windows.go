package ear

import (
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
	IsPlaying   bool
	Position    time.Duration
	LastUpdated time.Time
}

// QueryCurrentSession queries the currently active media session
func (r *WinRTMediaReader) QueryCurrentSession() (*MediaSnapshot, error) {
	if r.manager == nil {
		return nil, ole.NewError(ole.E_FAIL)
	}

	session, err := r.manager.GetCurrentSession()
	if err != nil || session == nil {
		return nil, nil // No active session playing right now
	}
	defer session.Release()

	snap := &MediaSnapshot{
		LastUpdated: time.Now(),
	}

	// 1. Playback Info (Playing / Paused)
	playbackInfo, err := session.GetPlaybackInfo()
	if err == nil && playbackInfo != nil {
		defer playbackInfo.Release()
		status, err := playbackInfo.GetPlaybackStatus()
		if err == nil {
			// 4 = GlobalSystemMediaTransportControlsSessionPlaybackStatusPlaying
			snap.IsPlaying = (status == 4)
		}
	}

	// 2. Timeline Properties (Track Position)
	timelineProps, err := session.GetTimelineProperties()
	if err == nil && timelineProps != nil {
		defer timelineProps.Release()
		// GetPosition returns a foundation.TimeSpan (100-nanosecond units)
		vtbl := (*[9]uintptr)(unsafe.Pointer(timelineProps.RawVTable))
		var timeSpan int64
		hr, _, _ := syscall.SyscallN(vtbl[7], uintptr(unsafe.Pointer(timelineProps)), uintptr(unsafe.Pointer(&timeSpan)))
		if hr == 0 && timeSpan > 0 {
			snap.Position = time.Duration(timeSpan * 100)
		}
	}

	// 3. Media Properties (Title, Artist, Album)
	mediaPropsOp, err := session.TryGetMediaPropertiesAsync()
	if err == nil && mediaPropsOp != nil {
		defer mediaPropsOp.Release()
		propsPtr, err := awaitWinRTAsync(mediaPropsOp, 500*time.Millisecond)
		if err == nil && propsPtr != nil {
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

	return snap, nil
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
