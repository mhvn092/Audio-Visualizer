package replay

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"time"

	"visualizer/internal/clock"
)

var frecMagic = [4]byte{'F', 'R', 'E', 'C'}

const frecVersion uint16 = 1

// FrameRecord holds one point in time with Features and Clock state.
type FrameRecord struct {
	Features clock.Features
	Clock    clock.Clock
}

// Recorder serializes streams of Features + Clock into compact binary files.
type Recorder struct {
	file       *os.File
	sampleRate float64
	frameCount uint32
}

// CreateRecorder opens a file and writes the FREC header.
func CreateRecorder(path string, sampleRate float64) (*Recorder, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create frec file: %w", err)
	}

	r := &Recorder{
		file:       f,
		sampleRate: sampleRate,
	}

	// Write magic (4), version (2), sampleRate (8), frameCount placeholder (4)
	if _, err := f.Write(frecMagic[:]); err != nil {
		f.Close()
		return nil, err
	}
	if err := binary.Write(f, binary.LittleEndian, frecVersion); err != nil {
		f.Close()
		return nil, err
	}
	if err := binary.Write(f, binary.LittleEndian, sampleRate); err != nil {
		f.Close()
		return nil, err
	}
	if err := binary.Write(f, binary.LittleEndian, uint32(0)); err != nil {
		f.Close()
		return nil, err
	}

	return r, nil
}

// WriteFrame records one hop frame.
func (r *Recorder) WriteFrame(feat clock.Features, clk clock.Clock) error {
	w := r.file

	// 1. Timestamp (int64 nanoseconds)
	if err := binary.Write(w, binary.LittleEndian, feat.T.Nanoseconds()); err != nil {
		return err
	}

	// 2. Bands (64 float32)
	if err := binary.Write(w, binary.LittleEndian, feat.Bands); err != nil {
		return err
	}

	// 3. Elements (Kick, Snare, Hat, Vocal)
	if err := binary.Write(w, binary.LittleEndian, feat.Kick); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Snare); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Hat); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Vocal); err != nil {
		return err
	}

	// 4. Loudness, Centroid, Flatness
	if err := binary.Write(w, binary.LittleEndian, feat.Loudness); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Centroid); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Flatness); err != nil {
		return err
	}

	// 5. Chroma (12 float32)
	if err := binary.Write(w, binary.LittleEndian, feat.Chroma); err != nil {
		return err
	}

	// 6. Silent byte
	var sByte uint8
	if feat.Silent {
		sByte = 1
	}
	if err := binary.Write(w, binary.LittleEndian, sByte); err != nil {
		return err
	}

	// 7. Derived: Bass, Mid, Treble, Onset
	if err := binary.Write(w, binary.LittleEndian, feat.Bass); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Mid); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Treble); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, feat.Onset); err != nil {
		return err
	}

	// 8. Clock state: BPM, Beat, BeatPhase, Bar, BeatInBar, Phrase, BarInPhrase, TempoConf, Section
	if err := binary.Write(w, binary.LittleEndian, clk.BPM); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, clk.Beat); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, clk.BeatPhase); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, int32(clk.Bar)); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, int32(clk.BeatInBar)); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, int32(clk.Phrase)); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, int32(clk.BarInPhrase)); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, clk.TempoConf); err != nil {
		return err
	}
	if err := binary.Write(w, binary.LittleEndian, int32(clk.Section)); err != nil {
		return err
	}

	r.frameCount++
	return nil
}

// Close finalizes the frameCount in the header and closes the file.
func (r *Recorder) Close() error {
	if r.file == nil {
		return nil
	}
	defer r.file.Close()

	// Seek to frame count position (14 bytes in: 4 magic + 2 version + 8 sampleRate)
	if _, err := r.file.Seek(14, io.SeekStart); err == nil {
		_ = binary.Write(r.file, binary.LittleEndian, r.frameCount)
	}
	return nil
}

// ReadFREC reads an entire .frec file into memory.
func ReadFREC(path string) ([]FrameRecord, float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open frec: %w", err)
	}
	defer f.Close()

	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil || magic != frecMagic {
		return nil, 0, fmt.Errorf("invalid frec magic")
	}

	var version uint16
	if err := binary.Read(f, binary.LittleEndian, &version); err != nil || version != frecVersion {
		return nil, 0, fmt.Errorf("unsupported frec version: %d", version)
	}

	var sampleRate float64
	if err := binary.Read(f, binary.LittleEndian, &sampleRate); err != nil {
		return nil, 0, err
	}

	var frameCount uint32
	if err := binary.Read(f, binary.LittleEndian, &frameCount); err != nil {
		return nil, 0, err
	}

	records := make([]FrameRecord, 0, frameCount)

	for {
		var nano int64
		if err := binary.Read(f, binary.LittleEndian, &nano); err != nil {
			if err == io.EOF {
				break
			}
			return nil, sampleRate, err
		}

		var rec FrameRecord
		rec.Features.T = time.Duration(nano)
		rec.Clock.T = rec.Features.T

		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Bands); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Kick); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Snare); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Hat); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Vocal); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Loudness); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Centroid); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Flatness); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Chroma); err != nil {
			return nil, sampleRate, err
		}

		var sByte uint8
		if err := binary.Read(f, binary.LittleEndian, &sByte); err != nil {
			return nil, sampleRate, err
		}
		rec.Features.Silent = (sByte != 0)

		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Bass); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Mid); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Treble); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Features.Onset); err != nil {
			return nil, sampleRate, err
		}

		var bar, beatInBar, phrase, barInPhrase, sec int32
		if err := binary.Read(f, binary.LittleEndian, &rec.Clock.BPM); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Clock.Beat); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Clock.BeatPhase); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &bar); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &beatInBar); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &phrase); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &barInPhrase); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &rec.Clock.TempoConf); err != nil {
			return nil, sampleRate, err
		}
		if err := binary.Read(f, binary.LittleEndian, &sec); err != nil {
			return nil, sampleRate, err
		}

		rec.Clock.Bar = int(bar)
		rec.Clock.BeatInBar = int(beatInBar)
		rec.Clock.Phrase = int(phrase)
		rec.Clock.BarInPhrase = int(barInPhrase)
		rec.Clock.Section = clock.SectionKind(sec)

		records = append(records, rec)
	}

	return records, sampleRate, nil
}
