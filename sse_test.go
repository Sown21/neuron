package main

import (
	"strings"
	"testing"
)

func TestWriteSSENeutralisesLineBreaks(t *testing.T) {
	var out strings.Builder
	payload := "<p>sonde KO\r\nevent: warnings\rdata: <img src=x onerror=alert(1)>\n</p>"

	writeSSE(&out, "warnings", payload)

	frame := out.String()
	if !strings.HasPrefix(frame, "event: warnings\ndata: ") || !strings.HasSuffix(frame, "\n\n") {
		t.Fatalf("trame mal formée : %q", frame)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(frame, "event: warnings\ndata: "), "\n\n")
	if strings.ContainsAny(body, "\r\n") {
		t.Errorf("le contenu ne doit contenir ni \\r ni \\n, sinon il peut injecter des lignes SSE : %q", body)
	}
}

func TestWriteSSEDefaultEvent(t *testing.T) {
	var out strings.Builder

	writeSSE(&out, "", "<div>apps</div>")

	if out.String() != "data: <div>apps</div>\n\n" {
		t.Errorf("trame = %q", out.String())
	}
}
