package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type CreatePayment struct {
	Amount   string `json:"amount"`
	Merchant string `json:"merchant"`
}

// decode is the hardened JSON reader: a size cap, no unknown fields, and
// exactly one JSON value.
func decode(r io.Reader, v any) error {
	dec := json.NewDecoder(io.LimitReader(r, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after the JSON object")
	}
	return nil
}

func main() {
	inputs := []string{
		`{"amount":"USD 10.50","merchant":"m_1"}`,
		`{"amount":"USD 10.50","amout":"typo"}`,
		`{"amount":"USD 1"} {"amount":"USD 2"}`,
		`{"amount":` + strings.Repeat(" ", 2000) + `"USD 1"}`, // over the 1 KiB cap
	}
	for _, in := range inputs {
		var p CreatePayment
		err := decode(strings.NewReader(in), &p)
		fmt.Printf("%-45.45q -> %+v err=%v\n", in, p, err)
	}

	// Readers compose like Unix pipes: join two sources, cap the total.
	r := io.LimitReader(io.MultiReader(strings.NewReader("hello, "), strings.NewReader("reader and more")), 13)
	b, _ := io.ReadAll(r)
	fmt.Printf("%q\n", b)
}
