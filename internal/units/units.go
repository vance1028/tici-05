// Package units is the arithmetic every board in this service is printed from.
//
// Nothing here uses floating point. A battery's state of health is an integer count of
// ten-thousandths (8000 means 80.00 per cent), capacity is whole milliamp-hours,
// internal resistance is whole micro-ohms, mass is whole grams and avoided emissions
// are whole grams of CO2 equivalent. Every division rounds half away from zero and
// states what it does when the denominator is zero, because a pack with no cells
// recorded against it is an ordinary thing to be asked about rather than an accident.
// The consequence is that two runs over the same numbers print the same digits on every
// machine and on every architecture - which matters here, because these numbers decide
// whether a pack goes back into a vehicle or into a shredder.
package units

// Scale is how many parts a whole is cut into: 8000 means 8000 parts in ten thousand,
// that is 80.00 per cent.
const Scale = 10000

// Div divides and rounds half away from zero.
//
// It is the only rounding in the service. Truncation would bias every ratio towards
// zero, and a bias that small is exactly the kind that survives review and then decides
// a grade.
func Div(top, bottom int64) int64 {
	if bottom == 0 {
		return 0
	}
	neg := (top < 0) != (bottom < 0)
	t, b := top, bottom
	if t < 0 {
		t = -t
	}
	if b < 0 {
		b = -b
	}
	q := (2*t + b) / (2 * b)
	if neg {
		return -q
	}
	return q
}

// Ratio is one quantity as a share of another, in ten-thousandths. A whole of zero has
// no share to speak of, which is 0 rather than a failure.
func Ratio(part, whole int64) int64 {
	if whole <= 0 {
		return 0
	}
	return Div(part*Scale, whole)
}

// SOH is measured capacity as a share of the rated capacity, in ten-thousandths.
func SOH(measuredMAh, ratedMAh int64) int64 {
	return Ratio(measuredMAh, ratedMAh)
}

// Mean is the average of a run of numbers, rounded half away from zero. An empty run
// has no average, which is 0.
func Mean(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	var total int64
	for _, v := range values {
		total += v
	}
	return Div(total, int64(len(values)))
}

// Spread is the difference between the largest and the smallest of a run. An empty run
// has no spread, which is 0.
func Spread(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	lo, hi := values[0], values[0]
	for _, v := range values {
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	return hi - lo
}

// MaxDeviation is how far the furthest value sits from the mean of the run, in the same
// unit as the values.
func MaxDeviation(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	mean := Mean(values)
	var worst int64
	for _, v := range values {
		d := v - mean
		if d < 0 {
			d = -d
		}
		if d > worst {
			worst = d
		}
	}
	return worst
}

// Text writes a ten-thousandths value the way every board prints it: a signed decimal
// with two places, so 8000 reads as 80.00 and -5 reads as -0.05.
func Text(value int64) string {
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	whole := value / 100
	frac := value % 100
	return sign + itoa(whole) + "." + pad2(frac)
}

// Percent writes a ten-thousandths value as a percentage string with two places.
func Percent(value int64) string {
	return Text(value) + "%"
}

// itoa writes a non-negative number without going through fmt.
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [24]byte
	at := len(b)
	for n > 0 {
		at--
		b[at] = byte('0' + n%10)
		n /= 10
	}
	return string(b[at:])
}

// pad2 writes a number below one hundred with two digits.
func pad2(n int64) string {
	if n < 10 {
		return "0" + itoa(n)
	}
	return itoa(n)
}
