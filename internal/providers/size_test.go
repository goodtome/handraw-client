package providers

import "testing"

func TestSizeForRatioAndResolution(t *testing.T) {
	cases := []struct {
		ratio string
		res   string
		want  string
	}{
		{"16:9", "4k", "4096x2304"},
		{"3:4", "4k", "3072x4096"},
		{"1:1", "4k", "4096x4096"},
		{"16:9", "2k", "2048x1152"},
		{"3:4", "2k", "1536x2048"},
		{"16:9", "1k", "1536x1024"},
		{"3:4", "", "1024x1536"},
	}
	for _, tc := range cases {
		if got := SizeForRatioAndResolution(tc.ratio, tc.res); got != tc.want {
			t.Fatalf("SizeForRatioAndResolution(%q, %q) = %q, want %q", tc.ratio, tc.res, got, tc.want)
		}
	}
}
