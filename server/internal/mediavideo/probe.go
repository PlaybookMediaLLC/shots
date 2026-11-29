// Package mediavideo reads the facts scheduling checks from an MP4 or
// QuickTime upload: duration, display size and codecs. It reads the file once
// as a stream and keeps only the bounded moov box in memory.
package mediavideo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"

	mp4 "github.com/abema/go-mp4"
)

// Info is what one upload holds. A zero DurationMs means the container does
// not state it (a fragmented file without mehd, for example).
type Info struct {
	DurationMs int
	// Width and Height are the display size, after the track's rotation.
	Width, Height int
	// Codecs are the sample entry types in track order, such as avc1 or mp4a.
	Codecs []string
	// FPS is the average frame rate of the primary video track, when stated.
	FPS float64
	// Faststart is true when the moov box precedes the first mdat box.
	Faststart bool
	// Fragmented is true when movie fragments (mvex/moof) are present.
	Fragmented bool
	// HasVideo and HasAudio record which elementary track types were detected.
	HasVideo bool
	HasAudio bool
}

// ErrInvalid is a file that is not a readable MP4 or QuickTime movie.
var ErrInvalid = errors.New("the video is not a complete MP4 or QuickTime movie")

// moovLimit bounds the metadata held in memory, whatever the file claims.
const moovLimit = 32 << 20

// Probe consumes r to its end, or to the first malformed box.
func Probe(r io.Reader) (Info, error) {
	var moov []byte
	data, typed, faststart, sawMoof := false, false, false, false
	header := make([]byte, 16)
	for boxes := 0; ; boxes++ {
		if boxes > 10000 {
			return Info{}, ErrInvalid
		}
		if _, err := io.ReadFull(r, header[:8]); err == io.EOF {
			break
		} else if err != nil {
			return Info{}, ErrInvalid
		}
		size, kind, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), string(header[4:8]), uint64(8)
		if size == 1 {
			if _, err := io.ReadFull(r, header[8:16]); err != nil {
				return Info{}, ErrInvalid
			}
			size, headerSize = binary.BigEndian.Uint64(header[8:16]), 16
		}
		if boxes == 0 {
			// Both containers open with ftyp; older QuickTime files may open with a wide, free or mdat atom.
			typed = kind == "ftyp" || kind == "wide" || kind == "free" || kind == "mdat" || kind == "moov"
			if !typed {
				return Info{}, ErrInvalid
			}
		}
		if size == 0 {
			// The last box runs to the end of the file.
			data = data || kind == "mdat"
			if _, err := io.Copy(io.Discard, r); err != nil {
				return Info{}, ErrInvalid
			}
			break
		}
		if size < headerSize {
			return Info{}, ErrInvalid
		}
		body := size - headerSize
		switch kind {
		case "moov":
			if moov != nil || size > moovLimit {
				return Info{}, ErrInvalid
			}
			if !data {
				faststart = true
			}
			moov = make([]byte, size)
			copy(moov, header[:headerSize])
			if _, err := io.ReadFull(r, moov[headerSize:]); err != nil {
				return Info{}, ErrInvalid
			}
			continue
		case "mdat":
			data = data || body > 0
		case "moof":
			data = data || body > 0
			sawMoof = true
		}
		if n, err := io.CopyN(io.Discard, r, int64(body)); err != nil || n != int64(body) {
			return Info{}, ErrInvalid
		}
	}
	if moov == nil || !data {
		return Info{}, ErrInvalid
	}
	info, err := readMovie(moov)
	if err != nil {
		return Info{}, err
	}
	info.Faststart = faststart
	if sawMoof {
		info.Fragmented = true
	}
	return info, nil
}

// ProbeRange inspects top-level MP4/QuickTime boxes via targeted inclusive
// byte-range reads [start, end], skipping over large mdat payloads instead of
// downloading gigabytes of video data. Transport errors from readRange are
// propagated unwrapped so callers can distinguish storage outages from ErrInvalid.
func ProbeRange(totalSize int64, readRange func(start, end int64) ([]byte, error)) (Info, error) {
	if totalSize < 8 {
		return Info{}, ErrInvalid
	}
	const (
		windowSize    = 64 << 10
		maxRangeReads = 64
	)
	var (
		offset     int64
		buf        []byte
		bufOff     int64
		moov       []byte
		data       bool
		typed      bool
		faststart  bool
		sawMoof    bool
		rangeReads int
	)
	fetchRange := func(start, end int64) ([]byte, error) {
		rangeReads++
		if rangeReads > maxRangeReads {
			return nil, ErrInvalid
		}
		return readRange(start, end)
	}
	readSlice := func(pos, n int64) ([]byte, error) {
		if pos < 0 || n <= 0 || n > totalSize-pos {
			return nil, ErrInvalid
		}
		if pos >= bufOff && pos+n <= bufOff+int64(len(buf)) {
			rel := pos - bufOff
			return buf[rel : rel+n], nil
		}
		fetchLen := max(n, windowSize)
		end := min(totalSize-1, pos+fetchLen-1)
		chunk, err := fetchRange(pos, end)
		if err != nil {
			return nil, err
		}
		if int64(len(chunk)) < n {
			return nil, ErrInvalid
		}
		buf, bufOff = chunk, pos
		return buf[:n], nil
	}
	for boxes := 0; offset < totalSize; boxes++ {
		if boxes > 10000 {
			return Info{}, ErrInvalid
		}
		hdr, err := readSlice(offset, 8)
		if err != nil {
			return Info{}, err
		}
		size, kind, headerSize := uint64(binary.BigEndian.Uint32(hdr[:4])), string(hdr[4:8]), uint64(8)
		if size == 1 {
			ext, err := readSlice(offset+8, 8)
			if err != nil {
				return Info{}, err
			}
			size, headerSize = binary.BigEndian.Uint64(ext), 16
		}
		if boxes == 0 {
			typed = kind == "ftyp" || kind == "wide" || kind == "free" || kind == "mdat" || kind == "moov"
			if !typed {
				return Info{}, ErrInvalid
			}
		}
		if size == 0 {
			data = data || (kind == "mdat" && uint64(totalSize-offset) > headerSize)
			break
		}
		remaining := uint64(totalSize - offset)
		if size < headerSize || size > math.MaxInt64 || size > remaining {
			return Info{}, ErrInvalid
		}
		body := size - headerSize
		switch kind {
		case "moov":
			if moov != nil || size > moovLimit {
				return Info{}, ErrInvalid
			}
			if !data {
				faststart = true
			}
			if size > windowSize {
				// Read large moov directly without double-buffering inside buf.
				moovBytes, err := fetchRange(offset, offset+int64(size)-1)
				if err != nil {
					return Info{}, err
				}
				if uint64(len(moovBytes)) < size {
					return Info{}, ErrInvalid
				}
				moov = moovBytes[:size]
			} else {
				moovBytes, err := readSlice(offset, int64(size))
				if err != nil {
					return Info{}, err
				}
				moov = append([]byte(nil), moovBytes...)
			}
		case "mdat":
			data = data || body > 0
		case "moof":
			data = data || body > 0
			sawMoof = true
		}
		offset += int64(size)
		if moov != nil && data {
			break
		}
	}
	if moov == nil || !data {
		return Info{}, ErrInvalid
	}
	info, err := readMovie(moov)
	if err != nil {
		return Info{}, err
	}
	info.Faststart = faststart
	if sawMoof {
		info.Fragmented = true
	}
	return info, nil
}

type track struct {
	handler          string
	width, height    uint32
	matrix           [9]int32
	codecs           []string
	mediaTimescale   uint32
	sampleCount      uint64
	sampleDuration   uint64
}

func readMovie(moov []byte) (Info, error) {
	var (
		movie    *mp4.Mvhd
		fragment uint64
		hasMvex  bool
		tracks   []*track
		boxes    int
	)
	_, err := mp4.ReadBoxStructure(bytes.NewReader(moov), func(h *mp4.ReadHandle) (any, error) {
		boxes++
		if boxes > 10000 || len(h.Path) > 12 {
			return nil, ErrInvalid
		}
		path := make([]string, len(h.Path))
		for i, t := range h.Path {
			path[i] = t.String()
		}
		full := strings.Join(path, "/")
		var current *track
		if len(h.Params) > 0 {
			current, _ = h.Params[0].(*track)
		}
		switch full {
		case "moov":
			return h.Expand()
		case "moov/mvex":
			hasMvex = true
			return h.Expand()
		case "moov/trak":
			if len(tracks) >= 16 {
				return nil, ErrInvalid
			}
			current = &track{}
			tracks = append(tracks, current)
			return h.Expand(current)
		case "moov/trak/mdia", "moov/trak/mdia/minf", "moov/trak/mdia/minf/stbl":
			return h.Expand(current)
		case "moov/trak/mdia/minf/stbl/stsd":
			return h.Expand(current)
		case "moov/mvhd", "moov/mvex/mehd", "moov/trak/tkhd", "moov/trak/mdia/hdlr", "moov/trak/mdia/mdhd", "moov/trak/mdia/minf/stbl/stts":
			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, ErrInvalid
			}
			switch b := box.(type) {
			case *mp4.Mvhd:
				movie = b
			case *mp4.Mehd:
				fragment = b.GetFragmentDuration()
			case *mp4.Tkhd:
				current.width, current.height, current.matrix = b.Width>>16, b.Height>>16, b.Matrix
			case *mp4.Hdlr:
				current.handler = string(b.HandlerType[:])
			case *mp4.Mdhd:
				current.mediaTimescale = b.Timescale
			case *mp4.Stts:
				for _, entry := range b.Entries {
					current.sampleCount += uint64(entry.SampleCount)
					current.sampleDuration += uint64(entry.SampleCount) * uint64(entry.SampleDelta)
				}
			}
			return nil, nil
		}
		if len(path) == 7 && path[5] == "stsd" && current != nil {
			current.codecs = append(current.codecs, strings.TrimSpace(path[6]))
		}
		return nil, nil
	})
	if err != nil || movie == nil || movie.Timescale == 0 {
		return Info{}, ErrInvalid
	}
	info := Info{Fragmented: hasMvex}
	duration := movie.GetDuration()
	if duration == 0 {
		duration = fragment
	}
	if ms := duration * 1000 / uint64(movie.Timescale); ms < 1<<31 {
		info.DurationMs = int(ms)
	}
	for _, t := range tracks {
		info.Codecs = append(info.Codecs, t.codecs...)
		if t.handler == "soun" {
			info.HasAudio = true
		}
		if t.handler != "vide" {
			continue
		}
		info.HasVideo = true
		if info.Width != 0 {
			continue
		}
		info.Width, info.Height = int(t.width), int(t.height)
		// A quarter turn (b and c set, a and d zero) swaps the displayed sides.
		if t.matrix[0] == 0 && t.matrix[4] == 0 && t.matrix[1] != 0 && t.matrix[3] != 0 {
			info.Width, info.Height = info.Height, info.Width
		}
		if t.mediaTimescale > 0 && t.sampleCount > 0 && t.sampleDuration > 0 {
			fps := float64(t.sampleCount) * float64(t.mediaTimescale) / float64(t.sampleDuration)
			if fps > 0 && fps <= 240 {
				info.FPS = math.Round(fps*100) / 100
			}
		}
	}
	if info.Width == 0 || info.Height == 0 {
		return Info{}, ErrInvalid
	}
	return info, nil
}
