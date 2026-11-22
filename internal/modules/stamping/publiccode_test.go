package stamping

import "testing"

func TestGeneratePublicCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		c, err := GeneratePublicCode()
		if err != nil {
			t.Fatal(err)
		}
		if !IsValidPublicCode(c) {
			t.Fatalf("format salah: %s", c)
		}
		if seen[c] {
			t.Fatalf("duplikat: %s", c)
		}
		seen[c] = true
	}
}

func TestIsValidPublicCodeRejects(t *testing.T) {
	for _, c := range []string{"", "MOCK-1-600", "MKU-0000-0000-0000", "mku-AAAA-AAAA-AAAA", "MKU-AAAA-AAAA", "MKU-AAAA-AAAA-AAAA-AAAA", "MKU-AAAA-AAAA-AAA'"} {
		if IsValidPublicCode(c) {
			t.Fatalf("seharusnya ditolak: %q", c)
		}
	}
}

func TestMaskFileName(t *testing.T) {
	cases := map[string]string{
		"kontrak-sewa.pdf": "kon***.pdf",
		"ab.pdf":           "ab***.pdf",
		"noext":            "noe***",
	}
	for in, want := range cases {
		if got := maskFileName(in); got != want {
			t.Fatalf("%s: got %s want %s", in, got, want)
		}
	}
}
