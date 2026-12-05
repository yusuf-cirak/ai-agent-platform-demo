package k8s

import "testing"

func TestWorkspaceVolume(t *testing.T) {
	if v := workspaceVolume("", "s1"); v.EmptyDir == nil || v.PersistentVolumeClaim != nil {
		t.Errorf("no size -> emptyDir, got %+v", v.VolumeSource)
	}
	a, b := workspaceVolume("1Gi", "aaaa-1111"), workspaceVolume("1Gi", "bbbb-2222")
	if a.PersistentVolumeClaim == nil || a.EmptyDir != nil {
		t.Fatalf("size set -> PVC, got %+v", a.VolumeSource)
	}
	if a.PersistentVolumeClaim.ClaimName == b.PersistentVolumeClaim.ClaimName {
		t.Error("two sessions must never share a workspace claim")
	}
}

func TestRuntimeClassPtr(t *testing.T) {
	if runtimeClassPtr("") != nil {
		t.Error("empty runtime class must be nil (default runtime, no RuntimeClass)")
	}
	p := runtimeClassPtr("gvisor")
	if p == nil || *p != "gvisor" {
		t.Fatalf("want *string 'gvisor', got %v", p)
	}
}
