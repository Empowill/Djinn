//go:build !linux && !darwin

package dictation

type sherpaRecognizer struct{}

func openSherpa(_, _ string) (*sherpaRecognizer, error) { return nil, ErrUnsupported }

func (*sherpaRecognizer) Transcribe([]float32) (string, error) { return "", ErrUnsupported }

func (*sherpaRecognizer) Close() {}
