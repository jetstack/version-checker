package api

import "testing"

func TestMatchesSHA(t *testing.T) {
	tests := map[string]struct {
		tag  ImageTag
		sha  string
		want bool
	}{
		"exact match": {
			tag:  ImageTag{SHA: "sha256:abc"},
			sha:  "sha256:abc",
			want: true,
		},
		"no match": {
			tag:  ImageTag{SHA: "sha256:abc"},
			sha:  "sha256:def",
			want: false,
		},
		"child match": {
			tag:  ImageTag{SHA: "sha256:abc", Children: []*ImageTag{{SHA: "sha256:def"}}},
			sha:  "sha256:def",
			want: true,
		},
		"empty sha does not match a tag with a digest": {
			tag:  ImageTag{SHA: "sha256:abc"},
			sha:  "",
			want: false,
		},
		"empty sha does not match a tag with an empty sha": {
			tag:  ImageTag{SHA: ""},
			sha:  "",
			want: false,
		},
		"empty sha does not match a child with an empty sha": {
			tag:  ImageTag{SHA: "sha256:abc", Children: []*ImageTag{{SHA: ""}}},
			sha:  "",
			want: false,
		},
		"real sha does not match a tag with an empty sha": {
			tag:  ImageTag{SHA: ""},
			sha:  "sha256:abc",
			want: false,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := tc.tag.MatchesSHA(tc.sha); got != tc.want {
				t.Errorf("MatchesSHA(%q) = %v, want %v", tc.sha, got, tc.want)
			}
		})
	}
}
