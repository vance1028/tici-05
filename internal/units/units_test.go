package units

import "testing"

func TestDivRoundsHalfAwayFromZero(t *testing.T) {
	for _, one := range []struct {
		top, bottom, want int64
	}{
		{10, 4, 3},
		{-10, 4, -3},
		{10, -4, -3},
		{-10, -4, 3},
		{6, 4, 2},
		{-6, 4, -2},
		{2, 4, 1},
		{1, 4, 0},
		{0, 4, 0},
		{7, 1, 7},
		{100, 3, 33},
		{-100, 3, -33},
	} {
		if got := Div(one.top, one.bottom); got != one.want {
			t.Fatalf("Div(%d, %d) = %d, want %d", one.top, one.bottom, got, one.want)
		}
	}
}

func TestDivByZeroIsZero(t *testing.T) {
	for _, top := range []int64{-9, 0, 9} {
		if got := Div(top, 0); got != 0 {
			t.Fatalf("Div(%d, 0) = %d, want 0", top, got)
		}
	}
}

func TestRatioIsInTenThousandths(t *testing.T) {
	for _, one := range []struct {
		part, whole, want int64
	}{
		{1, 1, Scale},
		{1, 2, 5000},
		{836, 1000, 8360},
		{0, 1000, 0},
		{3, 8, 3750},
		{1, 3, 3333},
		{2, 3, 6667},
	} {
		if got := Ratio(one.part, one.whole); got != one.want {
			t.Fatalf("Ratio(%d, %d) = %d, want %d", one.part, one.whole, got, one.want)
		}
	}
}

func TestRatioOfNothingIsZero(t *testing.T) {
	for _, whole := range []int64{0, -1} {
		if got := Ratio(50, whole); got != 0 {
			t.Fatalf("Ratio(50, %d) = %d, want 0", whole, got)
		}
	}
}

func TestSOHOfTheDatasetsOwnPacks(t *testing.T) {
	// Six cells each, rated 30000 mAh, the weakest cell deciding.
	for _, one := range []struct {
		weakest, want int64
	}{
		{4180, 8360},
		{3600, 7200},
		{2600, 5200},
		{1400, 2800},
		{600, 1200},
	} {
		if got := SOH(one.weakest*6, 30000); got != one.want {
			t.Fatalf("SOH of a pack whose weakest cell is %d mAh = %d, want %d",
				one.weakest, got, one.want)
		}
	}
}

func TestMeanSpreadAndDeviation(t *testing.T) {
	values := []int64{4180, 4190, 4200, 4200, 4205, 4210}
	if got := Mean(values); got != 4198 {
		t.Fatalf("Mean = %d, want 4198", got)
	}
	if got := Spread(values); got != 30 {
		t.Fatalf("Spread = %d, want 30", got)
	}
	if got := MaxDeviation(values); got != 18 {
		t.Fatalf("MaxDeviation = %d, want 18", got)
	}
}

func TestMeanSpreadAndDeviationOfAnEmptyRun(t *testing.T) {
	if got := Mean(nil); got != 0 {
		t.Fatalf("Mean of nothing = %d, want 0", got)
	}
	if got := Spread(nil); got != 0 {
		t.Fatalf("Spread of nothing = %d, want 0", got)
	}
	if got := MaxDeviation(nil); got != 0 {
		t.Fatalf("MaxDeviation of nothing = %d, want 0", got)
	}
}

func TestSpreadOfAFlatRunIsZero(t *testing.T) {
	values := []int64{500, 500, 500}
	if got := Spread(values); got != 0 {
		t.Fatalf("Spread = %d, want 0", got)
	}
	if got := MaxDeviation(values); got != 0 {
		t.Fatalf("MaxDeviation = %d, want 0", got)
	}
}

func TestTextAndPercent(t *testing.T) {
	for _, one := range []struct {
		value int64
		text  string
	}{
		{8360, "83.60"},
		{0, "0.00"},
		{5, "0.05"},
		{-5, "-0.05"},
		{Scale, "100.00"},
		{1, "0.01"},
		{-8360, "-83.60"},
	} {
		if got := Text(one.value); got != one.text {
			t.Fatalf("Text(%d) = %q, want %q", one.value, got, one.text)
		}
		if got := Percent(one.value); got != one.text+"%" {
			t.Fatalf("Percent(%d) = %q, want %q", one.value, got, one.text+"%")
		}
	}
}
