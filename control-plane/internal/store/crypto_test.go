package store

import "testing"

func TestEncryptRoundTrip(t *testing.T) {
	for _, s := range []string{"", "hello", `{"Authorization":"Bearer ghp_secret"}`} {
		ct, err := Encrypt(s)
		if err != nil {
			t.Fatalf("encrypt %q: %v", s, err)
		}
		if s != "" && ct == s {
			t.Fatalf("ciphertext equals plaintext for %q", s)
		}
		pt, err := Decrypt(ct)
		if err != nil {
			t.Fatalf("decrypt: %v", err)
		}
		if pt != s {
			t.Fatalf("round-trip: got %q want %q", pt, s)
		}
	}
	// tampered ciphertext must fail (GCM auth)
	ct, _ := Encrypt("secret")
	if _, err := Decrypt(ct + "QUFB"); err == nil {
		t.Fatal("expected decrypt failure on tampered ciphertext")
	}
}
