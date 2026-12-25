//go:build !race

package benchmark

func raceDetectorEnabled() bool {
	return false
}
