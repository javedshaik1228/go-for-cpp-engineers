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

An hour a day, at your own pace, you build **`payd`**, a payments and
double-entry ledger service, one step per day, against tests the course
provides. There's no finish line to race: each day is a step, and the site
keeps your place. By the end of Part 5, `payd` does all of this:

- talks gRPC to simulated banks, with circuit breakers
- survives duplicate requests with idempotency keys
- keeps Postgres consistent under concurrent debits
- publishes events through a transactional outbox
- delivers signed webhooks from a worker pool
- shuts down cleanly on `SIGTERM`
- ships as a container with sensible `GOMAXPROCS` and `GOMEMLIMIT`.

[Start Day 1](course/day-01.md){ .md-button .md-button--primary }
[Set up your workspace](setup.md){ .md-button }

New here? [How to read the course](conventions.md) explains the page layout,
the timer and the Run buttons.

## The days

<div class="day-map" markdown>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 1 · the language</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-01/"><b>D01</b><span>Packages, zero values and errors</span></a></li>
<li class="is-ready"><a href="course/day-02/"><b>D02</b><span>Methods and integers that wrap</span></a></li>
<li class="is-ready"><a href="course/day-03/"><b>D03</b><span>Matching errors and fuzzing</span></a></li>
<li class="is-ready"><a href="course/day-04/"><b>D04</b><span>Slices and append</span></a></li>
<li class="is-ready"><a href="course/day-05/"><b>D05</b><span>Maps and strings</span></a></li>
<li class="is-ready"><a href="course/day-06/"><b>D06</b><span>Iterators and benchmarks</span></a></li>
<li class="is-ready"><a href="course/day-07/"><b>D07</b><span>Interfaces</span></a></li>
<li class="is-ready"><a href="course/day-08/"><b>D08</b><span>Typed nil and embedding</span></a></li>
<li class="is-ready"><a href="course/day-09/"><b>D09</b><span>Generics</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 2 · runtime and concurrency</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-10/"><b>D10</b><span>Stack or heap</span></a></li>
<li class="is-ready"><a href="course/day-11/"><b>D11</b><span>The garbage collector</span></a></li>
<li class="is-ready"><a href="course/day-12/"><b>D12</b><span>defer, panic and profiling</span></a></li>
<li class="is-ready"><a href="course/day-13/"><b>D13</b><span>Goroutines</span></a></li>
<li class="is-ready"><a href="course/day-14/"><b>D14</b><span>G, M and P</span></a></li>
<li class="is-ready"><a href="course/day-15/"><b>D15</b><span>Channels and select</span></a></li>
<li class="is-ready"><a href="course/day-16/"><b>D16</b><span>Context and deadlines</span></a></li>
<li class="is-ready"><a href="course/day-17/"><b>D17</b><span>errgroup and hedging</span></a></li>
<li class="is-ready"><a href="course/day-18/"><b>D18</b><span>Leaks and worker pools</span></a></li>
<li class="is-ready"><a href="course/day-19/"><b>D19</b><span>Mutexes and atomics</span></a></li>
<li class="is-ready"><a href="course/day-20/"><b>D20</b><span>singleflight and sharding</span></a></li>
<li class="is-ready"><a href="course/day-21/"><b>D21</b><span>Locks in practice</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 3 · services</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-22/"><b>D22</b><span>TCP, io and the HTTP server</span></a></li>
<li class="is-ready"><a href="course/day-23/"><b>D23</b><span>Routing and middleware</span></a></li>
<li class="is-ready"><a href="course/day-24/"><b>D24</b><span>JSON, clients and metrics</span></a></li>
<li class="is-ready"><a href="course/day-25/"><b>D25</b><span>gRPC and circuit breakers</span></a></li>
<li class="is-ready"><a href="course/day-26/"><b>D26</b><span>Retries and interceptors</span></a></li>
<li class="is-ready"><a href="course/day-27/"><b>D27</b><span>Tracing and testing gRPC</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 4 · data</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-28/"><b>D28</b><span>Postgres in your workspace</span></a></li>
<li class="is-ready"><a href="course/day-29/"><b>D29</b><span>Isolation and optimistic locking</span></a></li>
<li class="is-ready"><a href="course/day-30/"><b>D30</b><span>Row locks and migrations</span></a></li>
<li class="is-ready"><a href="course/day-31/"><b>D31</b><span>Retries under SERIALIZABLE</span></a></li>
<li class="is-ready"><a href="course/day-32/"><b>D32</b><span>Idempotency keys</span></a></li>
<li class="is-ready"><a href="course/day-33/"><b>D33</b><span>Recovery points</span></a></li>
<li class="is-ready"><a href="course/day-34/"><b>D34</b><span>Redis cache-aside</span></a></li>
<li class="is-ready"><a href="course/day-35/"><b>D35</b><span>Dual writes and the outbox</span></a></li>
<li class="is-ready"><a href="course/day-36/"><b>D36</b><span>Relays and partitioned brokers</span></a></li>
<li class="is-ready"><a href="course/day-37/"><b>D37</b><span>Idempotent consumers</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 5 · running in production</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-38/"><b>D38</b><span>Leases and signed webhooks</span></a></li>
<li class="is-ready"><a href="course/day-39/"><b>D39</b><span>Bulkheads, backoff and dead letters</span></a></li>
<li class="is-ready"><a href="course/day-40/"><b>D40</b><span>Ordered shutdown</span></a></li>
<li class="is-ready"><a href="course/day-41/"><b>D41</b><span>Containers and memory limits</span></a></li>
<li class="is-ready"><a href="course/day-42/"><b>D42</b><span>Fault injection and incident labs</span></a></li>
<li class="is-ready"><a href="course/day-43/"><b>D43</b><span>Shipping payd</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 6 · distributed systems</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-44/"><b>D44</b><span>Consistency and read-your-writes</span></a></li>
<li class="is-ready"><a href="course/day-45/"><b>D45</b><span>Lamport and hybrid clocks</span></a></li>
<li class="is-ready"><a href="course/day-46/"><b>D46</b><span>Leases and fencing</span></a></li>
<li class="is-ready"><a href="course/day-47/"><b>D47</b><span>Consistent hashing</span></a></li>
<li class="is-ready"><a href="course/day-48/"><b>D48</b><span>Rebalancing and hot keys</span></a></li>
<li class="is-ready"><a href="course/day-49/"><b>D49</b><span>Quorums and read repair</span></a></li>
<li class="is-ready"><a href="course/day-50/"><b>D50</b><span>Raft: elections</span></a></li>
<li class="is-ready"><a href="course/day-51/"><b>D51</b><span>Raft: log replication</span></a></li>
<li class="is-ready"><a href="course/day-52/"><b>D52</b><span>Raft: failures and synctest</span></a></li>
<li class="is-ready"><a href="course/day-53/"><b>D53</b><span>Sagas</span></a></li>
<li class="is-ready"><a href="course/day-54/"><b>D54</b><span>Distributed rate limiting</span></a></li>
<li class="is-ready"><a href="course/day-55/"><b>D55</b><span>Load shedding and deadlines</span></a></li>
<li class="is-ready"><a href="course/day-56/"><b>D56</b><span>Gossip membership</span></a></li>
<li class="is-ready"><a href="course/day-57/"><b>D57</b><span>SLOs and tracing</span></a></li>
</ol>
</div>

<div class="day-map__week" markdown>
<p class="day-map__label">Part 7 · interview practice</p>
<ol class="day-map__days">
<li class="is-ready"><a href="course/day-58/"><b>D58</b><span>Design: payd at 10x</span></a></li>
<li class="is-ready"><a href="course/day-59/"><b>D59</b><span>Design: limiter, notifications</span></a></li>
<li class="is-ready"><a href="course/day-60/"><b>D60</b><span>Design: job queue</span></a></li>
<li class="is-ready"><a href="course/day-61/"><b>D61</b><span>Live coding</span></a></li>
<li class="is-ready"><a href="course/day-62/"><b>D62</b><span>Take-home</span></a></li>
<li class="is-ready"><a href="course/day-63/"><b>D63</b><span>Debugging and walkthrough</span></a></li>
</ol>
</div>
</div>

The [course overview](course/index.md) lists each day's topics, the C++
concepts it builds on, the capstone milestone and the interview drill.

## How a day works

A day is one hour: three 20-minute sessions with 5-minute breaks. The timer
in the header is built for it: start it when you're ready, work until the
chime, take the break. It never counts how far you are from the end.

| Session | What you do |
|---|---|
| S1 · Learn | Two or three ideas, picture first, mapped from C++, with the traps |
| S2 · Build | The day's step of `payd`, against the provided tests |
| S3 · Finish and explain | Get the tests green, then answer one question out loud and compare with the model answer |

Heavier days mark extra build items as **Stretch**. Nothing later depends on them.

## How the tests and solutions work

You keep two repos side by side:

- **The course repo** (this site's source). You finish a milestone every two
  to four days. `solutions/dayNN/` holds the complete, tested `payd` as it
  stands at the end of each milestone day. `make check` runs `go vet`,
  golangci-lint and `go test -race` on every snapshot.
- **Your `payd` repo**, which you build up day by day.

On the first day of a milestone, copy its tests into your repo. Each day
then makes its own share of them pass:

```sh
course sync 07 ~/code/payd
cd ~/code/payd && go test -run Store ./internal/ledger
```

The day page lists the exact types and signatures the tests compile against.
Hints and the reference solution sit in collapsed blocks, pulled straight from
`solutions/dayNN/`, so the code on the page is the code `make check` tests.

If you fall behind, catch up from a checkpoint instead of skipping ahead.
`course checkpoint 06 ~/code/payd` copies the complete solution as it stands
at the end of Day 6 into your repo, with your module path. Day 7 then starts
from green. Checkpoints exist for the days that end a milestone.

## Go 1.26, pinned

The course targets **Go 1.26.11** and no later release: no Go 1.27 features
anywhere, and the toolchain is pinned so newer installs can't leak in. The
[setup page](setup.md#go-version-policy) explains the policy and the
`GOTOOLCHAIN` pin.

## Interview prep

The [interview section](interview/index.md) maps the senior Go interview
checklist to the days that cover each item. It also profiles the 25
companies on your list. For each, it gives what's publicly known about the
interview process and stack, and the days and drills to prioritize.
