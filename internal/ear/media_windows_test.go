package ear

import (
	"testing"
)

func TestWinRTMediaReader_Query(t *testing.T) {
	reader, err := NewWinRTMediaReader()
	if err != nil {
		t.Skipf("WinRT not available on this system/environment: %v", err)
	}
	defer reader.Close()

	snap, err := reader.QueryCurrentSession()
	if err != nil {
		t.Logf("QueryCurrentSession error: %v", err)
	} else if snap != nil {
		t.Logf("WinRT Media: Title=%q, Artist=%q, Playing=%v", snap.Title, snap.Artist, snap.IsPlaying)
	} else {
		t.Log("No active media player session found")
	}
}
