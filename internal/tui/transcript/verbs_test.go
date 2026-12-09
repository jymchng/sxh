package transcript

import "testing"

// Claude Code 2.1.339's running form of a description (captured: "Verify
// live with no warning, then clean up" → "Verifying live …").
func TestRunningForm(t *testing.T) {
	for in, want := range map[string]string{
		"Verify live with no warning, then clean up": "Verifying live with no warning, then clean up",
		"Build the release binary":                   "Building the release binary",
		"Run the unit tests":                         "Running the unit tests",
		"Check the first thing":                      "Checking the first thing",
		"Build and test the package":                 "Building and testing the package",
		"Fetch the page, then parse it":              "Fetching the page, then parsing it",
		"Create a file and then verify it":           "Creating a file and then verifying it",
		"Test then the tests pass":                   "Testing then the tests pass",
		"Survey the test layout":                     "",
		"List files":                                 "Listing files",
		"Commit the change":                          "Committing the change",
		"Write the notes":                            "Writing the notes",
		"Untie the knot":                             "",
		"re-run the suite":                           "re-running the suite",
		"Sync the mirror":                            "Syncing the mirror",
		"Read the file":                              "Reading the file",
		"":                                           "",
	} {
		if got := runningForm(in); got != want {
			t.Errorf("runningForm(%q) = %q, want %q", in, got, want)
		}
	}
}
