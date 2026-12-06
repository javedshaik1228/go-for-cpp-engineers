package main

import "fmt"

func main() {
	base := make([]int, 3, 4) // len 3, one spare slot
	a := append(base, 1)      // fits: shares base's array
	b := append(base, 2)      // also fits: overwrites the same slot!
	fmt.Println("a:", a, "b:", b)

	c := append(base[:3:3], 3) // full slice expression caps capacity: forces a copy
	c[0] = 99
	fmt.Println("base:", base, "c:", c)

	// Growth: watch capacity jump as append reallocates.
	var s []int
	last := -1
	for i := range 2000 {
		s = append(s, i)
		if cap(s) != last {
			fmt.Printf("len=%-4d cap=%d\n", len(s), cap(s))
			last = cap(s)
		}
	}
}
