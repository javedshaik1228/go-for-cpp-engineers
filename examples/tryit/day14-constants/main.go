package main

import "fmt"

const limitBytes = 536870912 // 512 MiB, an untyped constant

func main() {
	// Constant arithmetic is exact, with arbitrary precision. This product is
	// 483183820.8, so a constant conversion to int64 doesn't compile:
	//
	//     const soft = int64(limitBytes * 0.9) // error: truncated
	//
	// Try it: uncomment that line and run.

	// At run time the same expression is float64 math, and the conversion
	// truncates toward zero.
	raw := int64(limitBytes)
	soft := int64(float64(raw) * 0.9)
	fmt.Println("GOMEMLIMIT target:", soft)

	// Or stay in integers: no floats at all.
	fmt.Println("integer fraction: ", raw*9/10)

	// Untyped constants are exact; float64 variables aren't.
	const exact = 0.1 + 0.2
	a, b := 0.1, 0.2
	fmt.Println(exact == 0.3, a+b == 0.3, a+b)
}
