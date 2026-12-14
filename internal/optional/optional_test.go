package optional

import "testing"

func TestValueOnNonePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Value on None did not panic")
		}
	}()
	None[int]().Value()
}

func TestMapOnNoneDoesNotCall(t *testing.T) {
	called := false
	got := Map(None[int](), func(int) int {
		called = true
		return 1
	})
	if called || got.IsPresent() {
		t.Fatal("Map on None must not call the function or produce a value")
	}
}
