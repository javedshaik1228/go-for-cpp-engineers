package main

import (
	"cmp"
	"fmt"
)

// Number is a constraint: the type set of everything Sum accepts.
type Number interface {
	~int | ~int64 | ~float64
}

func Sum[T Number](xs []T) T {
	var total T
	for _, x := range xs {
		total += x
	}
	return total
}

func MaxBy[T any, K cmp.Ordered](xs []T, key func(T) K) T {
	best := xs[0]
	for _, x := range xs[1:] {
		if key(x) > key(best) {
			best = x
		}
	}
	return best
}

type Cents int64 // ~int64 lets named types in

func describe(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case fmt.Stringer:
		return "Stringer: " + x.String()
	case int, int64:
		return fmt.Sprintf("integer %v", x)
	default:
		return fmt.Sprintf("something else: %T", x)
	}
}

func (c Cents) String() string { return fmt.Sprintf("$%d.%02d", c/100, c%100) }

func main() {
	fmt.Println(Sum([]int{1, 2, 3}), Sum([]float64{0.5, 0.25}), Sum([]Cents{150, 275}))
	words := []string{"go", "gopher", "cpp"}
	fmt.Println(MaxBy(words, func(s string) int { return len(s) }))
	for _, v := range []any{nil, Cents(1999), 42, 3.5} {
		fmt.Println(describe(v))
	}
}
