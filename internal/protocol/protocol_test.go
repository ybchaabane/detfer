package protocol

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestWriteReadRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := Request{ProtocolMajor: Major, ProtocolMinor: Minor, RequestID: "1", Method: "job.get", Params: map[string]string{"job_id": "gamma:1"}}
	if err := Write(&buf, want); err != nil {
		t.Fatal(err)
	}
	var got Request
	if err := Read(bufio.NewReader(&buf), &got); err != nil {
		t.Fatal(err)
	}
	if got.Method != want.Method || got.RequestID != want.RequestID || got.ProtocolMajor != Major {
		t.Fatalf("got %+v", got)
	}
}

func TestReadRejectsOversizedLine(t *testing.T) {
	line := strings.Repeat("a", maxLine+1) + "\n"
	var got Request
	err := Read(bufio.NewReader(strings.NewReader(line)), &got)
	if err == nil || !strings.Contains(err.Error(), "RPC line exceeds") {
		t.Fatalf("oversized read = %v", err)
	}
}

func TestReadAcceptsLineLongerThanDefaultBuffer(t *testing.T) {
	payload := strings.Repeat("x", 5000)
	var buf bytes.Buffer
	if err := Write(&buf, map[string]string{"data": payload}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := Read(bufio.NewReader(&buf), &got); err != nil {
		t.Fatal(err)
	}
	if got["data"] != payload {
		t.Fatalf("payload length = %d", len(got["data"]))
	}
}

func TestReadRejectsInvalidJSON(t *testing.T) {
	var got Request
	if err := Read(bufio.NewReader(strings.NewReader("not-json\n")), &got); err == nil {
		t.Fatal("expected invalid JSON to fail")
	}
}
