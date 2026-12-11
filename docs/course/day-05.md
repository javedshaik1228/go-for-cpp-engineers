# Day 5 · Maps and strings

Today the ledger posts entries, kept in maps keyed by account. Go maps and strings look like their C++ cousins and behave differently in ways that matter: iteration order, missing keys, and bytes versus characters.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Maps. Strings. Map traps. Strings: bytes, runes and copies |
| S2 | [Build](#s2-build) | Posting |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** posting validates and applies balanced entries, and you know what a missing key reads as and why map order is random.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Maps

`map[K]V` is a hash table. `K` must be **comparable** (`==` is defined):
strings, numbers, pointers, and structs or arrays of comparable fields, so
`money.Currency` works as a key. Slices, maps and functions don't.

=== "C++"

    ```cpp
    std::unordered_map<std::string, Account> accounts;
    auto it = accounts.find(id);
    if (it == accounts.end()) { /* not found */ }
    accounts[id];            // inserts a default-constructed Account
    auto dup = accounts;     // deep copy
    ```

=== "Go"

    ```go
    accounts := make(map[AccountID]*account)
    a, ok := accounts[id]  // comma-ok: ok is false and a is nil if absent
    if !ok { /* not found */ }
    _ = accounts["nope"]   // a missing key reads as the zero value; nothing is inserted
    alias := accounts      // the same map: a map value is a handle, not the table
    dup := maps.Clone(accounts)
    delete(accounts, id)
    ```

Two differences from C++ matter today. Reading a missing key never inserts.
And a map variable is a reference to the runtime's table, so passing it to a
function lets that function modify your map. A set is
`map[K]struct{}`. The empty struct takes no space. The ledger uses one for
entry IDs.

### Strings

A Go `string` is an immutable sequence of bytes: a pointer and a length, 16
bytes. Source code is UTF-8 and so, by convention, are strings, but nothing
enforces it. `len` counts bytes, `s[i]` is a byte, and `range` decodes UTF-8
and yields runes (code points) with their byte offsets.

=== "C++"

    ```cpp
    std::string s = "héllo";   // owning, mutable, 6 bytes of UTF-8
    std::string_view v = s;    // non-owning: dangles if s goes away
    s[0] = 'H';                // fine
    ```

=== "Go"

    ```go
    s := "héllo"
    fmt.Println(len(s)) // 6: bytes
    fmt.Println(s[1])   // 195: the first byte of é
    for i, r := range s {
        fmt.Print(i, ":", string(r), " ") // 0:h 1:é 3:l 4:l 5:o
    }
    sub := s[1:3]  // "é": shares memory with s, can't dangle
    b := []byte(s) // a mutable copy
    // s[0] = 'H'  // compile error: strings are immutable
    ```

Think of a Go string as a `string_view` that the GC keeps valid and nobody
can write through. `[]byte` is the mutable form. Converting between the two
copies. Build strings with `strings.Builder` (Day 1's `Amount.String` does).

### Map traps

- **A nil map reads fine and panics on write.** `var m map[string]int`
  gives `m["x"] == 0` and `len(m) == 0`, but `m["x"] = 1` panics with
  `assignment to entry in nil map`. Create maps with `make` or a literal,
  in your `New` function.
- **Iteration order is random, deliberately.** The runtime picks a
  different starting point each time, so code that depends on order fails
  early. When order matters, sort the keys: `slices.Sorted(maps.Keys(m))`.
- **Map elements aren't addressable.** `m["a"].Balance = x` is a compile
  error (`cannot assign to struct field m["a"].Balance in map`) because
  the table moves entries as it grows. Store pointers, as the ledger's
  `map[AccountID]*account` does, or read, modify and write back.
- **Concurrent writes are fatal.** Two goroutines writing a map without a
  lock can end the process with `fatal error: concurrent map writes`. That's
  not a panic, and `recover` can't catch it. Today's ledger isn't safe for
  concurrent use. Day 13 adds the mutex and the race detector.
- **Maps never shrink.** Deleting entries frees slots for reuse but keeps
  the memory. To give it back, copy the survivors into a new map.

!!! info "Internals"
    Since Go 1.24, maps are Swiss tables, the design behind
    `absl::flat_hash_map`. Slots are grouped in eights, each group with 8
    control bytes holding the slot's state and 7 bits of the key's hash. A
    lookup compares the whole control word against the hash at once (SIMD
    on amd64, bit tricks elsewhere) and only touches keys whose bits match.
    Go splits a big map into several tables of at most 1024 slots that grow
    independently, so one insert never rehashes the whole map.

### Strings: bytes, runes and copies

- `s[i]` is a byte and `len(s)` is a byte count. Use `range` or the
  `unicode/utf8` package for characters. Invalid UTF-8 decodes as
  `U+FFFD`, one byte at a time.
- `string(rune(65))` is `"A"`, not `"65"`. Use `strconv.Itoa`. `go vet`
  flags `string(i)` on a plain integer.
- `[]byte(s)` and `string(b)` copy. The compiler skips the copy in a few
  places, such as a map lookup `m[string(b)]`.
- A substring shares the original's memory, so a short substring of a huge
  string keeps all of it alive. `strings.Clone` makes an independent copy.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 4](day-04.md#s2-build). If Day 4 isn't green yet, finish it first.

### Posting {#s4-posting}

`Post` in three phases: validate, compute, apply. Validate the shape and the
per-currency sums, then compute every touched account's new balance
without changing anything, and only then assign the ID and timestamp and
apply. Copy the postings on the way in and on the way out.

```sh
go test -run 'Post' ./internal/ledger
```

`TestPostIsAllOrNothingOnBalanceOverflow` is the one that catches the
subtle bug: read it if it fails. `TestPostCopiesPostings` reads the ledger
through `History`, so it passes trivially against the stub and only proves
something after S5.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> What happens when you read a missing key from a Go map, write to a nil map, or range over a map twice?

??? note "Model answer"
    1. **Missing key:** you get the value type's zero value. Use `v, ok := m[k]` to tell a stored zero from a missing key.
    2. **Nil map:** reads work and return zero values, `len` is 0, but a write panics. Create maps with a literal or `make`.
    3. **Ranging twice** can give two different orders: the runtime randomises iteration order on purpose, so code can't come to depend on it. Sort the keys when order matters.
    4. **Concurrency:** a map is not safe for concurrent writes. The runtime may crash with `concurrent map writes`. Guard it with a mutex (Day 13).

## Wrap-up

Next: [Day 6 · Iterators and benchmarks](day-06.md), which carries on from here.
