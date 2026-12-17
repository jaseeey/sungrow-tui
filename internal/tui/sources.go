package tui

import "math"

// patternLength is how many arrows it takes to show the shares of each source, so each stands for a tenth.
const patternLength = 10

// sourcesOf estimates the watts each source contributes to what leaves the inverter on a line. The inverter reports
// only totals, so solar is taken to serve the home first, then the battery, then the grid, and the battery to serve the
// home before the grid.
func sourcesOf(n node, nodes [nodeCount]nodeView) [nodeCount]float64 {
	var supply, demand [nodeCount]float64
	for i, v := range nodes {
		if math.Abs(v.flow) >= idleWatts {
			supply[i], demand[i] = max(v.flow, 0), max(-v.flow, 0)
		}
	}
	for _, sink := range []node{home, battery, grid} {
		var watts [nodeCount]float64
		for _, source := range []node{solar, battery, grid} {
			watts[source] = min(supply[source], demand[sink])
			supply[source] -= watts[source]
			demand[sink] -= watts[source]
		}
		if sink == n {
			return watts
		}
	}
	return [nodeCount]float64{}
}

// arrowPattern spreads the sources evenly over a run of arrows in proportion to their watts. A line without a known
// source keeps its own color.
func arrowPattern(watts [nodeCount]float64, own node) [patternLength]node {
	var total, weights float64
	for _, w := range watts {
		total += w
	}
	if total == 0 {
		watts[own], total = 1, 1
	}
	var share, credit [nodeCount]float64
	for n, w := range watts {
		share[n] = math.Round(w / total * patternLength) // whole arrows, so small changes do not reshuffle the pattern
		weights += share[n]
	}
	var pattern [patternLength]node
	for i := range pattern {
		next := solar
		for n := range nodeCount {
			credit[n] += share[n]
			if credit[n] > credit[next] {
				next = n
			}
		}
		credit[next] -= weights
		pattern[i] = next
	}
	return pattern
}
