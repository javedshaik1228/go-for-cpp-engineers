package main

import (
	"fmt"
	"math"
)

type Account struct {
	Balance int64
	Name    string
	Tags    []string
}

func main() {
	var a Account // no constructor ran, yet every field is usable
	fmt.Printf("%+v nilTags=%v len=%d\n", a, a.Tags == nil, len(a.Tags))
	a.Tags = append(a.Tags, "new") // append works on a nil slice
	fmt.Println(a.Tags)

	// Signed overflow is defined in Go: it wraps, silently.
	var x int64 = math.MaxInt64
	x++
	fmt.Println("MaxInt64 + 1 =", x)

	// So money code checks before it adds.
	sum, ok := addChecked(math.MaxInt64-1, 5)
	fmt.Println(sum, ok)
}

func addChecked(a, b int64) (int64, bool) {
	s := a + b
	if (b > 0 && s < a) || (b < 0 && s > a) {
		return 0, false
	}
	return s, true
}
