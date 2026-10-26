package replay

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
)

// WAVData holds decoded mono float32 audio samples and metadata.
type WAVData struct {
	SampleRate    float64
	NumChannels   int
	BitsPerSample int
	Samples       []float32 // Mono normalized -1.0 to 1.0
}

// ReadWAVFile opens and parses an uncompressed PCM or IEEE Float WAV file.
func ReadWAVFile(path string) (*WAVData, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open wav: %w", err)
	}
	defer f.Close()

	return ReadWAV(f)
}

// ReadWAV decodes a WAV stream.
func ReadWAV(r io.Reader) (*WAVData, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, fmt.Errorf("read RIFF header: %w", err)
	}

	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return nil, fmt.Errorf("not a valid RIFF/WAVE file")
	}

	var audioFormat uint16
	var numChannels uint16
	var sampleRate uint32
	var bitsPerSample uint16
	var rawData []byte

	chunkHeader := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, chunkHeader); err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("read chunk header: %w", err)
		}

		chunkID := string(chunkHeader[0:4])
		chunkSize := binary.LittleEndian.Uint32(chunkHeader[4:8])

		switch chunkID {
		case "fmt ":
			fmtData := make([]byte, chunkSize)
			if _, err := io.ReadFull(r, fmtData); err != nil {
				return nil, fmt.Errorf("read fmt chunk: %w", err)
			}
			audioFormat = binary.LittleEndian.Uint16(fmtData[0:2])
			numChannels = binary.LittleEndian.Uint16(fmtData[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtData[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(fmtData[14:16])

		case "data":
			rawData = make([]byte, chunkSize)
			if _, err := io.ReadFull(r, rawData); err != nil {
				return nil, fmt.Errorf("read data chunk: %w", err)
			}

		default:
			// Skip unrecognized chunks (e.g. LIST, JUNK, ID3)
			if seeker, ok := r.(io.Seeker); ok {
				if _, err := seeker.Seek(int64(chunkSize), io.SeekCurrent); err != nil {
					return nil, err
				}
			} else {
				if _, err := io.CopyN(io.Discard, r, int64(chunkSize)); err != nil {
					return nil, err
				}
			}
		}

		// Handle odd-length chunk padding in RIFF specification
		if chunkSize%2 == 1 {
			var pad [1]byte
			_, _ = r.Read(pad[:])
		}
	}

	if len(rawData) == 0 {
		return nil, fmt.Errorf("no data chunk found in WAV")
	}

	channels := int(numChannels)
	if channels < 1 {
		channels = 1
	}

	var monoSamples []float32

	switch {
	case audioFormat == 1 && bitsPerSample == 16: // 16-bit PCM
		bytesPerFrame := channels * 2
		numFrames := len(rawData) / bytesPerFrame
		monoSamples = make([]float32, numFrames)

		for i := 0; i < numFrames; i++ {
			var sum float32
			offset := i * bytesPerFrame
			for ch := 0; ch < channels; ch++ {
				s := int16(binary.LittleEndian.Uint16(rawData[offset+ch*2 : offset+ch*2+2]))
				sum += float32(s) / 32768.0
			}
			monoSamples[i] = sum / float32(channels)
		}

	case audioFormat == 1 && bitsPerSample == 24: // 24-bit PCM
		bytesPerFrame := channels * 3
		numFrames := len(rawData) / bytesPerFrame
		monoSamples = make([]float32, numFrames)

		for i := 0; i < numFrames; i++ {
			var sum float32
			offset := i * bytesPerFrame
			for ch := 0; ch < channels; ch++ {
				b0 := rawData[offset+ch*3]
				b1 := rawData[offset+ch*3+1]
				b2 := rawData[offset+ch*3+2]
				// Sign extension
				s := int32(b0) | (int32(b1) << 8) | (int32(int8(b2)) << 16)
				sum += float32(s) / 8388608.0
			}
			monoSamples[i] = sum / float32(channels)
		}

	case audioFormat == 3 && bitsPerSample == 32: // 32-bit IEEE Float
		bytesPerFrame := channels * 4
		numFrames := len(rawData) / bytesPerFrame
		monoSamples = make([]float32, numFrames)

		for i := 0; i < numFrames; i++ {
			var sum float32
			offset := i * bytesPerFrame
			for ch := 0; ch < channels; ch++ {
				bits := binary.LittleEndian.Uint32(rawData[offset+ch*4 : offset+ch*4+4])
				sum += math.Float32frombits(bits)
			}
			monoSamples[i] = sum / float32(channels)
		}

	default:
		return nil, fmt.Errorf("unsupported WAV format: audioFormat=%d, bits=%d", audioFormat, bitsPerSample)
	}

	return &WAVData{
		SampleRate:    float64(sampleRate),
		NumChannels:   channels,
		BitsPerSample: int(bitsPerSample),
		Samples:       monoSamples,
	}, nil
}
