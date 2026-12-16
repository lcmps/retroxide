//go:build !race

package factory

// raceDetector is true when the tests run with -race, which slows the SQLite driver many times.
const raceDetector = false
