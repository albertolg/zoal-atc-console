package geo

// PointAlong is the place a distance along a path, measured from its first
// point: the last point where the path is shorter, the first where the
// distance is not positive. Each leg is interpolated straight, which at the
// lengths a plan draws is the line the dashboard draws anyway.
func PointAlong(path []Point, nm float64) Point {
	if len(path) == 0 {
		return Point{}
	}
	if nm <= 0 {
		return path[0]
	}
	for i := 0; i+1 < len(path); i++ {
		leg := path[i].DistanceNM(path[i+1])
		if leg >= nm && leg > 0 {
			fraction := nm / leg
			return At(
				path[i].LatitudeDeg+(path[i+1].LatitudeDeg-path[i].LatitudeDeg)*fraction,
				path[i].LongitudeDeg+(path[i+1].LongitudeDeg-path[i].LongitudeDeg)*fraction,
			)
		}
		nm -= leg
	}
	return path[len(path)-1]
}
