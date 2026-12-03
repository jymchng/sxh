//go:build !race

package app

// raceEnabled relaxes timing assertions under the race detector.
const raceEnabled = false
