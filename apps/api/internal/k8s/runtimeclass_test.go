package k8s

import "testing"

func TestRuntimeClassPtr(t *testing.T) {
	if runtimeClassPtr("") != nil {
		t.Error("empty runtime class must be nil (default runtime, no RuntimeClass)")
	}
	p := runtimeClassPtr("gvisor")
	if p == nil || *p != "gvisor" {
		t.Fatalf("want *string 'gvisor', got %v", p)
	}
}
