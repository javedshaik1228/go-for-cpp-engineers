// Command hello is the smallest useful Go program in the course: it shows
// multiple return values, the error-as-value convention, and zero values.
package main

import (
	"errors"
	"fmt"
	"os"
)

// errEmpty is a sentinel error: callers compare against it with errors.Is.
var errEmpty = errors.New("empty name")

func greet(name string) (string, error) {
	if name == "" {
		return "", errEmpty // the zero value of string is "", never garbage
	}
	return "hello, " + name, nil
}

func main() {
	msg, err := greet("gopher")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(msg)
}
