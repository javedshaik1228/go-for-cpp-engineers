// Package money represents monetary amounts as integer minor units of an
// ISO 4217 currency, with arithmetic that reports overflow and currency
// mismatches as errors instead of wrapping or mixing silently.
//
// Floating point never appears: 10.50 USD is stored as 1050 cents, and
// 10000 JPY as 10000 yen, because JPY has no minor unit.
package money
