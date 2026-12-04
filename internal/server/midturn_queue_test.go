package server

import (
	"slices"
	"testing"
)

// The mid-turn queue features are advertised in runtime.capabilities.
func TestMidTurnQueueFeaturesAdvertised(t *testing.T) {
	got := Features()
	for _, f := range []string{FeatureQueueMidTurn, FeatureNoticeMidTurn, FeatureQueueBatchStart, FeatureGoalMidTurn, FeatureSendNowCut} {
		if !slices.Contains(got, f) {
			t.Fatalf("feature %q not advertised: %v", f, got)
		}
	}
}
