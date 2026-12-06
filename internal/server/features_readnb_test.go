package server

import (
	"slices"
	"testing"
)

// TOOL-20..TOOL-25: the read, glob, notebook and tool-result media
// features are advertised in runtime.capabilities.
func TestReadGlobNotebookFeaturesAdvertised(t *testing.T) {
	got := Features()
	for _, f := range []string{FeatureToolRead, FeatureToolGlob, FeatureToolNotebookEdit, "tool_result_media"} {
		if !slices.Contains(got, f) {
			t.Fatalf("%s is not advertised: %v", f, got)
		}
	}
}
