//go:build race

package modeltest

func init() {
	shapeRuns, randomRuns = 20, 40
	laneSourceRuns, laneSourceFloor = 60, 10
}
