---
title: Home
---

# Go for C++ Engineers

You already know what the machine does: cache lines, memory orders, ownership,
syscalls. This course spends its time on what **Go does differently**, and why
those differences show up in senior interviews and production incidents:

- a garbage-collected runtime where the compiler, not you, decides stack vs heap
- an M:N scheduler with growable stacks instead of threads or stackless coroutines
- interfaces satisfied implicitly, with the vtable built at run time
- errors as values, `context` for cancellation, and a standard library built for
  network services

In 14 days at about 2.5 hours a day you build **`payd`**, a payments and
double-entry ledger service, one milestone per day, against tests the course
provides. By Day 14 it talks gRPC to simulated banks with circuit breakers,
survives duplicate requests with idempotency keys, keeps Postgres consistent
under concurrent debits, publishes events through a transactional outbox,
delivers signed webhooks from a worker pool, shuts down cleanly on `SIGTERM`,
and ships as a container with sane `GOMAXPROCS` and `GOMEMLIMIT`.

[Start Day 1](course/day-01.md){ .md-button .md-button--primary }
[Set up your workspace](setup.md){ .md-button }

New here? [How to read the course](conventions.md) explains the page layout,
the timer and the Run buttons.

## The 14 days

<div class="day-map" markdown>

<div class="day-map__week" markdown>
<p class="day-map__label">Week 1 · language, runtime, concurrency</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-01/"><b>D01</b><span>Modules, values, errors</span></a></li>
<li class="is-ready"><a href="course/day-02/"><b>D02</b><span>Slices, maps, iterators</span></a></li>
<li class="is-ready"><a href="course/day-03/"><b>D03</b><span>Interfaces, generics</span></a></li>
<li class="is-ready"><a href="course/day-04/"><b>D04</b><span>Memory, GC, profiling</span></a></li>
<li class="is-ready"><a href="course/day-05/"><b>D05</b><span>Goroutines, scheduler</span></a></li>
<li class="is-ready"><a href="course/day-06/"><b>D06</b><span>Context, errgroup, leaks</span></a></li>
<li class="is-ready"><a href="course/day-07/"><b>D07</b><span>sync, atomics, caches</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Week 2 · services, data, production</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-08/"><b>D08</b><span>net/http service</span></a></li>
<li class="is-ready"><a href="course/day-09/"><b>D09</b><span>gRPC, resilience</span></a></li>
<li class="is-ready"><a href="course/day-10/"><b>D10</b><span>Postgres, pgx</span></a></li>
<li class="is-ready"><a href="course/day-11/"><b>D11</b><span>Idempotency, Redis</span></a></li>
<li class="is-ready"><a href="course/day-12/"><b>D12</b><span>Outbox, events</span></a></li>
<li class="is-ready"><a href="course/day-13/"><b>D13</b><span>Webhooks, shutdown</span></a></li>
<li class="is-ready"><a href="course/day-14/"><b>D14</b><span>Production, war stories</span></a></li>
</ol>
</div>

</div>

The [course overview](course/index.md) lists each day's topics, the C++
concepts it builds on, the capstone milestone and the interview drill.

## How a day works

Each day is six 20-minute Pomodoro sessions with 5-minute breaks. The timer in
the header is built for it: start it, work until the chime, take the break.

| Session | What you do |
|---|---|
| S1 | Concepts, mapped from C++ |
| S2 | Go internals, and the traps your C++ instincts walk into |
| S3–S5 | Build the day's `payd` milestone against the provided tests |
| S6 | One spoken interview drill, then compare with the model answer |

Heavier days mark extra build items as **Stretch**. Nothing later depends on them.

## How the tests and solutions work

You keep two repos side by side:

- **The course repo** (this site's source). `solutions/dayNN/` holds the
  complete, tested `payd` as it stands at the **end** of day NN.
  `make check` runs `go vet`, golangci-lint and `go test -race` on every
  snapshot.
- **Your `payd` repo**, which you build up day by day.

Each morning, copy the day's tests into your repo and make them pass:

```sh
"$COURSE/scripts/sync-tests.sh" 07 ~/code/payd
cd ~/code/payd && go test -race ./...
```

The day page lists the exact types and signatures the tests compile against.
Hints and the reference solution sit in collapsed blocks, pulled straight from
`solutions/dayNN/`, so the code on the page is the code `make check` tests.

If you fall behind, catch up from a checkpoint instead of skipping a day:
`scripts/checkpoint.sh 06 ~/code/payd` copies the complete Day 6 solution into
your repo (with your module path) so Day 7 starts from green.

## Go 1.26, pinned

The course targets **Go 1.26.11** and no later release: no Go 1.27 features
anywhere, and the toolchain is pinned so newer installs can't leak in. The
[setup page](setup.md#go-version-policy) explains the policy and the
`GOTOOLCHAIN` pin.

## Interview prep

The [interview section](interview/index.md) maps the senior Go interview
checklist to the days that cover each item, and profiles the 25 companies on
your list: what's publicly known about their interview process and stack, and
which days and drills to prioritize for each.
