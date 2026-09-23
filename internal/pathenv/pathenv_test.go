package pathenv

import "testing"

func TestExpand(t *testing.T) {
	t.Setenv("PROJECT", "/project/example")
	t.Setenv("WORK", "/work/example")
	got, err := Expand("$PROJECT/data/${WORK}/run")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/project/example/data//work/example/run"; got != want {
		t.Fatalf("Expand() = %q, want %q", got, want)
	}
}

func TestExpandRejectsMissingVariable(t *testing.T) {
	if _, err := Expand("$DOES_NOT_EXIST/data"); err == nil {
		t.Fatal("expected missing variable error")
	}
}

func TestValidRoot(t *testing.T) {
	for _, root := range []string{"/project/example", "$PROJECT", "${PROJECT}/scratch"} {
		if !ValidRoot(root) {
			t.Fatalf("ValidRoot(%q) = false", root)
		}
	}
	for _, root := range []string{"relative", "$"} {
		if ValidRoot(root) {
			t.Fatalf("ValidRoot(%q) = true", root)
		}
	}
}

func TestJoinKeepsLeadingSlashRelativeToRoot(t *testing.T) {
	got, err := Join("/project/example", "/run42")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/project/example/run42" {
		t.Fatalf("Join() = %q", got)
	}
}
