package gateway

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestNormalizeExecStreamsEnsuresNonNilStream(t *testing.T) {
	in, out, errW := normalizeExecStreams(nil, nil, nil)
	if in != nil || out != nil {
		t.Fatalf("expected stdin/stdout to remain nil, got in=%v out=%v", in, out)
	}
	if errW != io.Discard {
		t.Fatalf("expected stderr to default to io.Discard when all streams are nil, got %v", errW)
	}

	var buf bytes.Buffer
	in, out, errW = normalizeExecStreams(strings.NewReader("hi"), &buf, nil)
	if in == nil || out != &buf || errW != nil {
		t.Fatalf("expected provided streams to remain unchanged, got in=%v out=%v err=%v", in, out, errW)
	}
}
