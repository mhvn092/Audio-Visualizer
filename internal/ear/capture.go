package ear

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"visualizer/internal/clock"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

type Capturer struct {
	analyzer atomic.Pointer[Analyzer]
	stopChan chan struct{}
}

func NewCapturer() *Capturer {
	c := &Capturer{
		stopChan: make(chan struct{}),
	}
	// Initial default analyzer (44100 Hz fallback before WASAPI reports hardware rate)
	c.analyzer.Store(NewAnalyzer(44100.0))
	return c
}

func (c *Capturer) GetFeatures() clock.Features {
	if a := c.analyzer.Load(); a != nil {
		return a.GetFeatures()
	}
	return clock.Features{Silent: true}
}

func (c *Capturer) GetClock() clock.Clock {
	if a := c.analyzer.Load(); a != nil {
		return a.GetClock()
	}
	return clock.Clock{BPM: 120.0}
}

// GetLatencyMs returns the estimated audio-to-analysis latency in milliseconds.
func (c *Capturer) GetLatencyMs() float64 {
	if a := c.analyzer.Load(); a != nil {
		return a.LatencyMs()
	}
	return 0
}

func (c *Capturer) Start() error {
	errChan := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
			errChan <- fmt.Errorf("CoInitializeEx failed: %w", err)
			return
		}
		defer ole.CoUninitialize()

		var mmde *wca.IMMDeviceEnumerator
		if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &mmde); err != nil {
			errChan <- fmt.Errorf("CoCreateInstance failed: %w", err)
			return
		}
		defer mmde.Release()

		var mmd *wca.IMMDevice
		if err := mmde.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &mmd); err != nil {
			errChan <- fmt.Errorf("GetDefaultAudioEndpoint failed: %w", err)
			return
		}
		defer mmd.Release()

		var ac *wca.IAudioClient
		if err := mmd.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &ac); err != nil {
			errChan <- fmt.Errorf("Activate IAudioClient failed: %w", err)
			return
		}
		defer ac.Release()

		var wfx *wca.WAVEFORMATEX
		if err := ac.GetMixFormat(&wfx); err != nil {
			errChan <- fmt.Errorf("GetMixFormat failed: %w", err)
			return
		}

		sampleRate := float64(wfx.NSamplesPerSec)
		// Atomic store of real sample rate analyzer BEFORE capture starts
		c.analyzer.Store(NewAnalyzer(sampleRate))

		var defaultPeriod, minimumPeriod wca.REFERENCE_TIME
		if err := ac.GetDevicePeriod(&defaultPeriod, &minimumPeriod); err != nil {
			defaultPeriod = 100000
		}

		if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, defaultPeriod, 0, wfx, nil); err != nil {
			errChan <- fmt.Errorf("Initialize WASAPI loopback failed: %w", err)
			return
		}

		var acc *wca.IAudioCaptureClient
		if err := ac.GetService(wca.IID_IAudioCaptureClient, &acc); err != nil {
			errChan <- fmt.Errorf("GetService IAudioCaptureClient failed: %w", err)
			return
		}
		defer acc.Release()

		if err := ac.Start(); err != nil {
			errChan <- fmt.Errorf("Start audio client failed: %w", err)
			return
		}
		defer ac.Stop()

		errChan <- nil // Signal successful audio capture start

		// Preallocate mono sample buffer to completely eliminate per-packet heap allocations
		monoSamples := make([]float32, 16384)
		lastPacketTime := time.Now()

		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-c.stopChan:
				return
			case <-ticker.C:
				var packetLength uint32
				if err := acc.GetNextPacketSize(&packetLength); err != nil || packetLength == 0 {
					// D2: Loopback sends no packets while idle/paused.
					// If >50ms pass without packets, synthesize zeros so features decay to silence.
					if time.Since(lastPacketTime) > 50*time.Millisecond {
						analyzer := c.analyzer.Load()
						if analyzer != nil {
							zerosCount := int(sampleRate * 0.050) // 50 ms of zeros
							if zerosCount > len(monoSamples) {
								zerosCount = len(monoSamples)
							}
							clear(monoSamples[:zerosCount])
							nowQPC := time.Duration(time.Now().UnixNano())
							analyzer.ProcessSamples(monoSamples[:zerosCount], nowQPC, true, false)
						}
						lastPacketTime = time.Now()
					}
					continue
				}

				for packetLength > 0 {
					var data *byte
					var framesAvailable uint32
					var flags uint32
					var devicePosition uint64
					var qpcPosition uint64

					if err := acc.GetBuffer(&data, &framesAvailable, &flags, &devicePosition, &qpcPosition); err != nil {
						break
					}

					lastPacketTime = time.Now()
					nFrames := int(framesAvailable)

					// Expand preallocated mono buffer if unexpectedly large
					if nFrames > len(monoSamples) {
						monoSamples = make([]float32, nFrames*2)
					}

					// QPC position is in 100 ns units
					audioTimestamp := time.Duration(qpcPosition * 100)
					if audioTimestamp == 0 {
						audioTimestamp = time.Duration(time.Now().UnixNano())
					}

					isSilent := (flags & wca.AUDCLNT_BUFFERFLAGS_SILENT) != 0
					isDiscontinuity := (flags & wca.AUDCLNT_BUFFERFLAGS_DATA_DISCONTINUITY) != 0

					analyzer := c.analyzer.Load()

					if analyzer != nil && nFrames > 0 {
						if isSilent {
							// Feed framesAvailable zeros to analyzer
							clear(monoSamples[:nFrames])
							analyzer.ProcessSamples(monoSamples[:nFrames], audioTimestamp, true, isDiscontinuity)
						} else if data != nil {
							channels := int(wfx.NChannels)
							bitsPerSample := int(wfx.WBitsPerSample)
							totalSamples := nFrames * channels

							if bitsPerSample == 32 {
								rawSamples := (*[1 << 26]float32)(unsafe.Pointer(data))[:totalSamples:totalSamples]
								for i := 0; i < nFrames; i++ {
									var sum float32
									base := i * channels
									for ch := 0; ch < channels; ch++ {
										sum += rawSamples[base+ch]
									}
									monoSamples[i] = sum / float32(channels)
								}
							} else if bitsPerSample == 16 {
								rawSamples := (*[1 << 26]int16)(unsafe.Pointer(data))[:totalSamples:totalSamples]
								for i := 0; i < nFrames; i++ {
									var sum float32
									base := i * channels
									for ch := 0; ch < channels; ch++ {
										sum += float32(rawSamples[base+ch]) / 32768.0
									}
									monoSamples[i] = sum / float32(channels)
								}
							}

							analyzer.ProcessSamples(monoSamples[:nFrames], audioTimestamp, false, isDiscontinuity)
						}
					}

					acc.ReleaseBuffer(framesAvailable)
					if err := acc.GetNextPacketSize(&packetLength); err != nil {
						break
					}
				}
			}
		}
	}()

	return <-errChan
}

func (c *Capturer) Stop() {
	close(c.stopChan)
}
