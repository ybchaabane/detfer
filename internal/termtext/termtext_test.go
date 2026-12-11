package termtext

import "testing"

func TestSafeEscapesControlSequences(t *testing.T) {
	got := Safe("ok\x1b]52;c;aGk=\x07\r\tdone\n")
	if got != "ok\\x1B]52;c;aGk=\\x07\n\tdone\n" {
		t.Fatalf("Safe = %q", got)
	}
}
