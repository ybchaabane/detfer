package main

import "testing"

func TestRootedPathRejectsTraversal(t *testing.T) {
	if _, err := rootedPath("/project/data", "run/../.. /escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := rootedPath("/project/data", "../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
}
