package dictation

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// ReadWAV reads a PCM WAV file (16-bit integers or 32-bit floats, any number of channels and any rate) as mono
// float32 at 16 kHz: the channels are averaged, the rate converted.
func ReadWAV(r io.Reader) ([]float32, error) {
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, fmt.Errorf("wav: %w", err)
	}
	if string(head[:4]) != "RIFF" || string(head[8:]) != "WAVE" {
		return nil, errors.New("wav: not a RIFF WAVE file")
	}
	var format, channels, bits uint16
	var rate uint32
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return nil, fmt.Errorf("wav: no data chunk: %w", err)
		}
		size := binary.LittleEndian.Uint32(ch[4:])
		switch string(ch[:4]) {
		case "fmt ":
			b := make([]byte, size)
			if _, err := io.ReadFull(r, b); err != nil || size < 16 {
				return nil, fmt.Errorf("wav: fmt chunk: %w", err)
			}
			format, channels = binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:])
			rate, bits = binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint16(b[14:])
			if format == 0xfffe && size >= 26 { // WAVE_FORMAT_EXTENSIBLE: the format is in the sub-format.
				format = binary.LittleEndian.Uint16(b[24:])
			}
		case "data":
			if channels == 0 || rate == 0 {
				return nil, errors.New("wav: data before fmt")
			}
			b := make([]byte, size)
			n, err := io.ReadFull(r, b)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, fmt.Errorf("wav: data: %w", err)
			}
			mono, err := decode(b[:n], format, bits, int(channels))
			if err != nil {
				return nil, err
			}
			return resample(mono, int(rate)), nil
		default:
			if _, err := io.CopyN(io.Discard, r, int64(size+size%2)); err != nil {
				return nil, fmt.Errorf("wav: %w", err)
			}
		}
	}
}

func decode(b []byte, format, bits uint16, channels int) ([]float32, error) {
	var width int
	var sample func([]byte) float32
	switch {
	case format == 1 && bits == 16:
		width = 2
		sample = func(p []byte) float32 { return float32(int16(binary.LittleEndian.Uint16(p))) / 32768 }
	case format == 3 && bits == 32:
		width = 4
		sample = func(p []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(p)) }
	default:
		return nil, fmt.Errorf("wav: format %d with %d bits is not read", format, bits)
	}
	n := len(b) / (width * channels)
	out := make([]float32, n)
	for i := range out {
		var sum float32
		for c := range channels {
			o := (i*channels + c) * width
			sum += sample(b[o : o+width])
		}
		out[i] = sum / float32(channels)
	}
	return out, nil
}

// resample converts mono sound at rate to 16 kHz: an integer ratio averages each group of samples (48 kHz: 3), any
// other interpolates linearly.
func resample(in []float32, rate int) []float32 {
	if rate == sampleRate {
		return in
	}
	if rate > sampleRate && rate%sampleRate == 0 {
		k := rate / sampleRate
		out := make([]float32, len(in)/k)
		for i := range out {
			var sum float32
			for _, v := range in[i*k : i*k+k] {
				sum += v
			}
			out[i] = sum / float32(k)
		}
		return out
	}
	n := int(int64(len(in)) * sampleRate / int64(rate))
	out := make([]float32, n)
	step := float64(rate) / sampleRate
	for i := range out {
		x := float64(i) * step
		j := int(x)
		if j+1 >= len(in) {
			out[i] = in[len(in)-1]
			continue
		}
		f := float32(x - float64(j))
		out[i] = in[j]*(1-f) + in[j+1]*f
	}
	return out
}
