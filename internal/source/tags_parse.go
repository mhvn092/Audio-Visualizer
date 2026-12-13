package source

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	vctx "visualizer/internal/context"
)

// ParseAudioTags reads container metadata, duration, and optional embedded artwork bytes
// from local WAV, FLAC, MP3 (ID3v2), OGG Vorbis, or M4A/MP4 files in pure Go.
func ParseAudioTags(path string) (TrackRef, []byte, error) {
	ref := TrackRef{
		Source:   "local",
		FilePath: path,
		Format:   FormatFromPath(path),
	}
	f, err := os.Open(path)
	if err != nil {
		return ref, nil, err
	}
	defer f.Close()

	var cover []byte
	switch ref.Format {
	case FormatWAV:
		err = parseWAV(f, &ref)
	case FormatFLAC:
		cover, err = parseFLAC(f, &ref)
	case FormatMP3:
		cover, err = parseMP3(f, &ref)
	case FormatOGG:
		err = parseOGG(f, &ref)
	case FormatM4A:
		cover, err = parseM4A(f, &ref)
	default:
		err = fmt.Errorf("unsupported audio format: %s", filepath.Ext(path))
	}
	if err != nil {
		return ref, cover, err
	}

	if ref.Title == "" {
		base := filepath.Base(path)
		ref.Title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	ref.HasEmbeddedArt = len(cover) > 0
	ref.Genres = vctx.NormalizeTags(ref.Genres)
	ref.TrackKey = vctx.NormalizeTrackKey(ref.Artist, ref.Title, int(math.Round(float64(ref.DurationSec))))
	return ref, cover, nil
}

func parseWAV(r io.ReadSeeker, ref *TrackRef) error {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return errors.New("not a RIFF/WAVE file")
	}
	var byteRate uint32
	var dataSize uint32
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return err
		}
		id := string(ch[0:4])
		size := binary.LittleEndian.Uint32(ch[4:8])
		padded := int64(size) + int64(size&1)
		switch id {
		case "fmt ":
			buf := make([]byte, minInt(int(size), 40))
			if _, err := io.ReadFull(r, buf); err != nil {
				return err
			}
			if len(buf) >= 12 {
				byteRate = binary.LittleEndian.Uint32(buf[8:12])
			}
			if padded > int64(len(buf)) {
				if _, err := r.Seek(padded-int64(len(buf)), io.SeekCurrent); err != nil {
					return err
				}
			}
		case "data":
			dataSize = size
			if _, err := r.Seek(padded, io.SeekCurrent); err != nil {
				return err
			}
		case "LIST":
			buf := make([]byte, minInt(int(size), 256*1024))
			if _, err := io.ReadFull(r, buf); err != nil {
				return err
			}
			if len(buf) >= 4 && string(buf[0:4]) == "INFO" {
				parseRIFFInfo(buf[4:], ref)
			}
			if padded > int64(len(buf)) {
				if _, err := r.Seek(padded-int64(len(buf)), io.SeekCurrent); err != nil {
					return err
				}
			}
		default:
			if _, err := r.Seek(padded, io.SeekCurrent); err != nil {
				return err
			}
		}
	}
	if byteRate > 0 && dataSize > 0 {
		ref.DurationSec = float32(dataSize) / float32(byteRate)
	}
	return nil
}

func parseRIFFInfo(b []byte, ref *TrackRef) {
	for i := 0; i+8 <= len(b); {
		tag := string(b[i : i+4])
		sz := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		i += 8
		if i+sz > len(b) {
			break
		}
		val := strings.TrimRight(string(b[i:i+sz]), "\x00 ")
		switch tag {
		case "INAM":
			ref.Title = val
		case "IART":
			ref.Artist = val
		case "IPRD":
			ref.Album = val
		case "IGNR":
			if val != "" {
				ref.Genres = append(ref.Genres, val)
			}
		case "ITRK":
			ref.TrackNumber, _ = parseSlashInt(val)
		}
		i += sz + (sz & 1)
	}
}

func parseFLAC(r io.ReadSeeker, ref *TrackRef) ([]byte, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return nil, err
	}
	if string(magic[:]) != "fLaC" {
		return nil, errors.New("not a FLAC stream")
	}
	var cover []byte
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF {
				break
			}
			return cover, err
		}
		isLast := (hdr[0] & 0x80) != 0
		blockType := hdr[0] & 0x7f
		length := int(hdr[1])<<16 | int(hdr[2])<<8 | int(hdr[3])

		switch blockType {
		case 0: // STREAMINFO
			buf := make([]byte, length)
			if _, err := io.ReadFull(r, buf); err != nil {
				return cover, err
			}
			if len(buf) >= 18 {
				sr := (uint32(buf[10]) << 12) | (uint32(buf[11]) << 4) | (uint32(buf[12]) >> 4)
				total := (uint64(buf[13]&0x0f) << 32) |
					(uint64(buf[14]) << 24) |
					(uint64(buf[15]) << 16) |
					(uint64(buf[16]) << 8) |
					uint64(buf[17])
				if sr > 0 && total > 0 {
					ref.DurationSec = float32(total) / float32(sr)
				}
			}
		case 4: // VORBIS_COMMENT
			if length > 2*1024*1024 {
				if _, err := r.Seek(int64(length), io.SeekCurrent); err != nil {
					return cover, err
				}
				break
			}
			buf := make([]byte, length)
			if _, err := io.ReadFull(r, buf); err != nil {
				return cover, err
			}
			parseVorbisCommentBlock(buf, ref)
		case 6: // PICTURE
			if length > 16*1024*1024 {
				if _, err := r.Seek(int64(length), io.SeekCurrent); err != nil {
					return cover, err
				}
				break
			}
			buf := make([]byte, length)
			if _, err := io.ReadFull(r, buf); err != nil {
				return cover, err
			}
			if pic := parseFLACPicture(buf); len(pic) > 0 && len(cover) == 0 {
				cover = pic
			}
		default:
			if _, err := r.Seek(int64(length), io.SeekCurrent); err != nil {
				return cover, err
			}
		}
		if isLast {
			break
		}
	}
	return cover, nil
}

func parseVorbisCommentBlock(buf []byte, ref *TrackRef) {
	pos := 0
	if pos+4 > len(buf) {
		return
	}
	vendorLen := int(binary.LittleEndian.Uint32(buf[pos : pos+4]))
	pos += 4 + vendorLen
	if pos+4 > len(buf) {
		return
	}
	count := int(binary.LittleEndian.Uint32(buf[pos : pos+4]))
	pos += 4
	for i := 0; i < count && pos+4 <= len(buf); i++ {
		l := int(binary.LittleEndian.Uint32(buf[pos : pos+4]))
		pos += 4
		if l < 0 || pos+l > len(buf) {
			break
		}
		kv := string(buf[pos : pos+l])
		pos += l
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(kv[:eq]))
		val := strings.TrimSpace(kv[eq+1:])
		applyTagKV(key, val, ref)
	}
}

func parseFLACPicture(buf []byte) []byte {
	pos := 4 // skip picture type
	if pos+4 > len(buf) {
		return nil
	}
	mimeLen := int(binary.BigEndian.Uint32(buf[pos : pos+4]))
	pos += 4 + mimeLen
	if pos+4 > len(buf) {
		return nil
	}
	descLen := int(binary.BigEndian.Uint32(buf[pos : pos+4]))
	pos += 4 + descLen + 16 // width, height, depth, indexed colors
	if pos+4 > len(buf) {
		return nil
	}
	dataLen := int(binary.BigEndian.Uint32(buf[pos : pos+4]))
	pos += 4
	if dataLen <= 0 || pos+dataLen > len(buf) {
		return nil
	}
	out := make([]byte, dataLen)
	copy(out, buf[pos:pos+dataLen])
	return out
}

func parseOGG(r io.ReadSeeker, ref *TrackRef) error {
	// Parse up to the first 64 KB to inspect Vorbis ID + Comment headers.
	buf := make([]byte, 64*1024)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	data := buf[:n]
	marker := []byte("\x03vorbis")
	if idx := bytes.Index(data, marker); idx >= 0 && idx+len(marker) < len(data) {
		parseVorbisCommentBlock(data[idx+len(marker):], ref)
	}
	return nil
}

func parseMP3(r io.ReadSeeker, ref *TrackRef) ([]byte, error) {
	var hdr [10]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	if string(hdr[0:3]) != "ID3" {
		return nil, nil
	}
	verMajor := hdr[3]
	tagSize := decodeSynchsafe32(hdr[6:10])
	if tagSize <= 0 || tagSize > 32*1024*1024 {
		return nil, nil
	}
	buf := make([]byte, tagSize)
	if _, err := io.ReadFull(r, buf); err != nil && err != io.ErrUnexpectedEOF {
		return nil, err
	}

	var cover []byte
	pos := 0
	if (hdr[5] & 0x40) != 0 && len(buf) >= 4 {
		extSize := int(binary.BigEndian.Uint32(buf[0:4]))
		if verMajor >= 4 {
			extSize = decodeSynchsafe32(buf[0:4])
		}
		if extSize > 0 && extSize < len(buf) {
			pos = extSize
		}
	}

	for pos+10 <= len(buf) {
		id := string(buf[pos : pos+4])
		if buf[pos] == 0 {
			break
		}
		var frameSize int
		if verMajor >= 4 {
			frameSize = decodeSynchsafe32(buf[pos+4 : pos+8])
		} else {
			frameSize = int(binary.BigEndian.Uint32(buf[pos+4 : pos+8]))
		}
		pos += 10
		if frameSize <= 0 || pos+frameSize > len(buf) {
			break
		}
		payload := buf[pos : pos+frameSize]
		pos += frameSize

		switch id {
		case "TIT2":
			ref.Title = decodeID3Text(payload)
		case "TPE1":
			ref.Artist = decodeID3Text(payload)
		case "TPE2":
			ref.AlbumArtist = decodeID3Text(payload)
		case "TALB":
			ref.Album = decodeID3Text(payload)
		case "TRCK":
			ref.TrackNumber, _ = parseSlashInt(decodeID3Text(payload))
		case "TPOS":
			ref.DiscNumber, _ = parseSlashInt(decodeID3Text(payload))
		case "TCON":
			if g := cleanGenreTag(decodeID3Text(payload)); g != "" {
				ref.Genres = append(ref.Genres, g)
			}
		case "TLEN":
			if ms, err := strconv.Atoi(strings.TrimSpace(decodeID3Text(payload))); err == nil && ms > 0 {
				ref.DurationSec = float32(ms) / 1000.0
			}
		case "APIC":
			if pic := parseID3APIC(payload); len(pic) > 0 && len(cover) == 0 {
				cover = pic
			}
		}
	}
	return cover, nil
}

func decodeSynchsafe32(b []byte) int {
	return (int(b[0]&0x7f) << 21) | (int(b[1]&0x7f) << 14) | (int(b[2]&0x7f) << 7) | int(b[3]&0x7f)
}

func decodeID3Text(payload []byte) string {
	if len(payload) < 2 {
		return ""
	}
	enc := payload[0]
	raw := payload[1:]
	switch enc {
	case 0: // ISO-8859-1
		raw = bytes.TrimRight(raw, "\x00")
		runes := make([]rune, len(raw))
		for i, c := range raw {
			runes[i] = rune(c)
		}
		return strings.TrimSpace(string(runes))
	case 1, 2: // UTF-16 with or without BOM
		if len(raw) < 2 {
			return ""
		}
		le := enc == 1
		if raw[0] == 0xFE && raw[1] == 0xFF {
			le = false
			raw = raw[2:]
		} else if raw[0] == 0xFF && raw[1] == 0xFE {
			le = true
			raw = raw[2:]
		}
		u16 := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			var v uint16
			if le {
				v = binary.LittleEndian.Uint16(raw[i : i+2])
			} else {
				v = binary.BigEndian.Uint16(raw[i : i+2])
			}
			if v == 0 {
				break
			}
			u16 = append(u16, v)
		}
		return strings.TrimSpace(string(utf16.Decode(u16)))
	default: // UTF-8 (enc == 3)
		return strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
	}
}

func parseID3APIC(payload []byte) []byte {
	if len(payload) < 4 {
		return nil
	}
	enc := payload[0]
	i := 1
	for i < len(payload) && payload[i] != 0 {
		i++
	}
	if i+2 >= len(payload) {
		return nil
	}
	i += 2 // skip NUL + picture type
	if enc == 1 || enc == 2 {
		for i+1 < len(payload) {
			if payload[i] == 0 && payload[i+1] == 0 {
				i += 2
				break
			}
			i += 2
		}
	} else {
		for i < len(payload) && payload[i] != 0 {
			i++
		}
		i++
	}
	if i >= len(payload) {
		return nil
	}
	out := make([]byte, len(payload)-i)
	copy(out, payload[i:])
	return out
}

func parseM4A(r io.ReadSeeker, ref *TrackRef) ([]byte, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return walkMP4Atoms(r, 0, end, ref)
}

func walkMP4Atoms(r io.ReadSeeker, start, end int64, ref *TrackRef) ([]byte, error) {
	var cover []byte
	pos := start
	for pos+8 <= end {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return cover, err
		}
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return cover, err
		}
		size := int64(binary.BigEndian.Uint32(hdr[0:4]))
		typ := string(hdr[4:8])
		hdrLen := int64(8)
		if size == 1 && pos+16 <= end {
			var ext [8]byte
			if _, err := io.ReadFull(r, ext[:]); err != nil {
				return cover, err
			}
			size = int64(binary.BigEndian.Uint64(ext[:]))
			hdrLen = 16
		} else if size == 0 {
			size = end - pos
		}
		if size < hdrLen || pos+size > end {
			break
		}
		payloadStart := pos + hdrLen
		atomEnd := pos + size

		switch typ {
		case "moov", "udta", "trak", "mdia", "ilst":
			if pic, _ := walkMP4Atoms(r, payloadStart, atomEnd, ref); len(pic) > 0 && len(cover) == 0 {
				cover = pic
			}
		case "meta":
			// FullBox has 4-byte version/flags before child boxes.
			if pic, _ := walkMP4Atoms(r, payloadStart+4, atomEnd, ref); len(pic) > 0 && len(cover) == 0 {
				cover = pic
			}
		case "mvhd":
			var buf [32]byte
			if _, err := io.ReadFull(r, buf[:minInt(32, int(atomEnd-payloadStart))]); err == nil {
				ver := buf[0]
				if ver == 0 {
					ts := binary.BigEndian.Uint32(buf[12:16])
					dur := binary.BigEndian.Uint32(buf[16:20])
					if ts > 0 && dur > 0 {
						ref.DurationSec = float32(dur) / float32(ts)
					}
				} else if ver == 1 && int(atomEnd-payloadStart) >= 32 {
					ts := binary.BigEndian.Uint32(buf[20:24])
					dur := binary.BigEndian.Uint64(buf[24:32])
					if ts > 0 && dur > 0 {
						ref.DurationSec = float32(dur) / float32(ts)
					}
				}
			}
		case "\xa9nam", "\xa9ART", "aART", "\xa9alb", "\xa9gen", "trkn", "disk", "covr":
			dataBytes, err := readMP4DataAtom(r, payloadStart, atomEnd)
			if err == nil && len(dataBytes) > 0 {
				switch typ {
				case "\xa9nam":
					ref.Title = string(dataBytes)
				case "\xa9ART":
					ref.Artist = string(dataBytes)
				case "aART":
					ref.AlbumArtist = string(dataBytes)
				case "\xa9alb":
					ref.Album = string(dataBytes)
				case "\xa9gen":
					ref.Genres = append(ref.Genres, string(dataBytes))
				case "trkn":
					if len(dataBytes) >= 4 {
						ref.TrackNumber = int(binary.BigEndian.Uint16(dataBytes[2:4]))
					}
				case "disk":
					if len(dataBytes) >= 4 {
						ref.DiscNumber = int(binary.BigEndian.Uint16(dataBytes[2:4]))
					}
				case "covr":
					cover = dataBytes
				}
			}
		}
		pos = atomEnd
	}
	return cover, nil
}

func readMP4DataAtom(r io.ReadSeeker, start, end int64) ([]byte, error) {
	pos := start
	for pos+16 <= end {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return nil, err
		}
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, err
		}
		sz := int64(binary.BigEndian.Uint32(hdr[0:4]))
		if sz < 16 || pos+sz > end {
			break
		}
		if string(hdr[4:8]) == "data" {
			valLen := sz - 16
			if valLen <= 0 || valLen > 16*1024*1024 {
				return nil, nil
			}
			if _, err := r.Seek(pos+16, io.SeekStart); err != nil {
				return nil, err
			}
			buf := make([]byte, valLen)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			return buf, nil
		}
		pos += sz
	}
	return nil, nil
}

func applyTagKV(key, val string, ref *TrackRef) {
	switch key {
	case "TITLE":
		ref.Title = val
	case "ARTIST":
		ref.Artist = val
	case "ALBUMARTIST", "ALBUM ARTIST":
		ref.AlbumArtist = val
	case "ALBUM":
		ref.Album = val
	case "GENRE":
		if val != "" {
			ref.Genres = append(ref.Genres, val)
		}
	case "TRACKNUMBER":
		ref.TrackNumber, _ = parseSlashInt(val)
	case "DISCNUMBER":
		ref.DiscNumber, _ = parseSlashInt(val)
	}
}

func parseSlashInt(s string) (int, int) {
	parts := strings.SplitN(strings.TrimSpace(s), "/", 2)
	a, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
	var b int
	if len(parts) > 1 {
		b, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
	}
	return a, b
}

func cleanGenreTag(g string) string {
	g = strings.TrimSpace(g)
	if strings.HasPrefix(g, "(") && strings.HasSuffix(g, ")") {
		g = strings.Trim(g, "()")
	}
	return g
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
