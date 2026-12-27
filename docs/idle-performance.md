# Linux idle performance — 2026-12-27

## Findings

The installed manager used **0.207% of one logical CPU** (median of three
60-second windows). The engine used **0.012%**. Two periodic costs were
visible: a full reconciliation every two seconds and, in this machine's
custom build, verification of a 27,952,312-byte engine about every 30 seconds.
I found redundant work within a reconciliation and on API connections.
There was no evidence of an idle feedback loop, repeated launches or repeated
KMonad validation.

The changes retain the two-second fallback, fresh discovery, content and
permission checks, snapshot validation, process ownership checks, backoff,
status heartbeat and watchdog. The isolated one-child cycle fell from
224 to 130 µs and from 526 to 307 allocations. **These are hot-loop results.**
They do not imply a 42% reduction on the live desktop.

In an isolated comparison including the local bundled-engine code, CPU fell
from **.17755% to .15669%** (−.02086 percentage points, **−12%**).
Neither the 50% reduction nor the <.1% target was demonstrated for that
build. Anonymous memory was higher in the first candidate run despite less
heap allocation. No deployment was performed.

### What was running

- Arch Linux 7.3.10-arch1-1, x86-64, Core Ultra 7 155U, 14 logical CPUs,
  X11, Go 1.27.5 (`nodwarf5`), tmpfs fixtures. Two external configurations
  (3,091 and 3,032 bytes), one running and one waiting. Two inotify watches;
  the third desired directory was absent. A separate event subscriber was
  present. No live configuration or keyboard data is included here.
- The requested checkout initially pointed to v0.3.4 (`eff95d8`). The live
  `/proc/<MainPID>/exe` and local installation were the same file and
  reported `dev-9932275-dirty`. A static, trimmed build from the separate
  modified `~/projects/kmonad-device-manager` checkout, with the packager's
  version and bundled engine digest linker values, reproduced its SHA-256
  **8a2e000d7379d7376459ff72c5355553bc45a3a415ad391e70e6697ea5ff19d1**.
  That checkout was left intact. This branch starts at upstream v2.0.0
  (`9932275`); it does not import the local engine packaging changes.
- `systemctl --user cat/show`: the unit links to the dotfiles service.
  `runtime.conf` repeats `ReadWritePaths=%t`. `Type=notify`,
  `NotifyAccess=main`, 30 s watchdog, 15 s stop timeout, delegated cgroup,
  200% quota, 512 MiB memory limit, 512 tasks, restart on failure.
  The optional user environment file is configured. Of the manager settings,
  only `KMONAD_CONFIG_DIR` was set in the running process. No poll, metrics,
  engine-command or Go runtime override. The service was never restarted.

### Live measurements

`tests/idle/cmd` sampled `/proc` only at window boundaries on the already
warm service. CPU = summed matched-thread `schedstat` runtime / elapsed
monotonic time × 100. All 10 manager and 51 engine threads matched.
User/system are process tick deltas (10 ms resolution here); memory is
`smaps_rollup` at the end. Switches are voluntary/involuntary totals for
the window. Reads/writes are `syscr/syscw`, not storage IOPS.

| Process/window | CPU % | CPU ms | user/sys ms | switches | reads/writes | RSS/PSS/anonymous KiB |
|---|---:|---:|---:|---:|---:|---:|
| Manager 1 | .20685 | 124.22 | 80/50 | 3285/17 | 4164/56 | 12240/10106/7668 |
| Manager 2 | .20106 | 120.77 | 80/30 | 4181/25 | 4167/59 | 12472/10338/7900 |
| Manager 3 | .21259 | 127.69 | 90/40 | 3304/29 | 4169/61 | 12348/10214/7776 |
| Engine 1 | .01921 | 11.53 | 10/0 | 307/23 | 93/14 | 13360/11449/8744 |
| Engine 2 | .00552 | 3.32 | 0/0 | 194/7 | 46/7 | 13360/11448/8744 |
| Engine 3 | .01213 | 7.29 | 0/0 | 160/11 | 45/7 | 13360/11448/8744 |

Independent dotfiles Rust `service_cost` run, 60 s: cgroup v2 **0.221%,
15.96 MiB anonymous**; manager .215%, 62.64 voluntary switches/s; engine
.006%, 3.30/s. The desktop was in normal use; activity was neither recorded
nor controlled. These values are compatible with variable short samples.
They don't explain every previous peak.

A separate 68-second series of one-second counter deltas showed 34 busy
poll bins. Typical polls read 22,406–22,414 bytes in 81–82 calls. Two bins
30 s apart read 27,974,726 bytes in 937 calls, using 19.27 and 23.22 ms
of CPU. The extra bytes exactly match the engine. The local
`KMonadAvailable` runs `verifyEngine` on the availability path; upstream
v2.0.0 uses `LookPath`. Those reads explain most of the live 56.58 MB/min
`rchar`; they do not prove physical disk reads. The independent watchdog
also showed small sends between polls.

## Work by trigger

| Trigger | Work and evidence |
|---|---|
| Bootstrap | `cmd` installs signal handling; `runService` validates settings, checks the executable and private snapshot workspace, locks, recovers only verified prior children, restores state, probes the version, starts the API, sends readiness and starts the watchdog. Metrics are optional. |
| Startup, poll, filesystem events, selected commands | The single owner calls `reconcile`, refreshes inventory, checks configuration permissions and content, device accessibility and identity, duplicate claims and child health, writes status, publishes state differences and refreshes desired watches. Successful idle runs had exactly 30 scans per minute at 2 s. |
| Linux discovery | Read `event*` capability bitmaps under sysfs, resolve paths and metadata, distinguish virtual outputs using virtual provenance and configured output names, check node access by opening and closing, match by device ID. No enumeration subprocess. The observed host had 17 event entries and two matching nodes. In a separate instrumented run, four pairs of availability closes took 5.9–12.1 ms **each in wall time**. A fake character device does not model this wait. |
| External `.kbd` files | Inventory shares parsed claims with the external registry. Supervision independently reads bounded content between metadata checks and hashes ready candidates. Formerly status parsed the files again: six opens per two-file pass, now four. Reports can reuse this pass's device and availability. Managed integrity checks still run. No cross-poll cache: an equal-size edit with restored mtime must be seen. |
| Validation and supervision | Start or changed identity/content requires a validated private snapshot; a failed update can leave the old mapping running. Wait goroutines block on their own children. The owner notices exits on its next pass and applies the existing jittered retry. Health includes PID start tick, executable, arguments and responsive state. The same healthy child formerly incurred three checks (supervision, status, public state); now one. An exited or replaced child cannot inherit a positive result. Signal-time ownership and post-validation device checks remain independent. |
| Writes and watches | Registry files are compared with their real contents/modes and repaired as needed. Status including `updated_at` is atomically rewritten each cycle. It and snapshots, temporary state and lock files are outside the watched directories in this layout. No idle self-trigger was observed. Custom overlapping paths need separate testing. The watcher normally diffs paths, retries absent ones and drains only the queued batch. It does not normally reinstall all watches. |
| Timers and input | The poll and half-period watchdog (15 s) are independent. Pings require recent owner progress. The child health timeout defaults to 60 s. Stop/validation timers and identification/probe workers are conditional. Ordinary input goes to the engine. Only explicit identification/scan operations request observation. No evidence of a per-key manager path during normal mapping. |
| Clients | `ps` reads persisted status. Metrics read atomics. `snapshot.get` performs current inventory and public-state work without a supervisor pass. Some list/mutation requests still cause follow-up work. Quickshell's backend reads snapshots and holds a CLI event stream; the server blocks on channels between events. Opening/closing a subscription previously requested a full pass. Passive subscriptions did not increase scan counts. |

## Experiments

The harness uses two generated ~3 KiB files, symlinks to `/dev/null` and
`/dev/zero` for connected nodes, absent links for waiting devices, private
status and registries and a fake shell engine blocking on a FIFO. Its dry-run
counter is separate from engine starts. The default synthetic discovery
adapter supplies fixed metadata; hotplug tests change the actual links used
for supervision. Optional `-idle.discovery` adds real Linux inventory probes,
which open and close nodes without reading or grabbing input. No live process
was traced. The owner tests omit service bootstrap and systemd. The Go test
process measures itself with `getrusage(RUSAGE_SELF)` and `ReadMemStats`
outside the timed interval; children are excluded.

Medians of three 60 s windows after 3 s warm-up per run. Separate processes
ran concurrently on the same laptop, including matched controls for the
one-child and Linux cases. Other work and CPU frequency were uncontrolled.
Compare work counts first. These are small samples, not significance tests.
User/system medians are independent, so they need not sum to median total.

| Scenario | Before CPU % [range] | After CPU % [range] | Δ percentage points (relative) | After user/sys ms | After voluntary/involuntary | After allocs, B/s, GC per min, goroutines |
|---|---|---|---|---|---|---|
| Neither ready | .03193 [.03111–.03590] | .02595 [.02400–.02792] | −.00598 (−19%) | 3.24/11.58 | 125/3 | 5647, 15067, 0, 4 |
| One ready | .04176 [.03966–.04191] | .02819 [.02655–.03358] | −.01357 (−32%) | 7.56/9.36 | 188/3 | 9261, 25844, 0, 5 |
| Both ready | .05532 [.05512–.06381] | .02954 [.02744–.03358] | −.02578 (−47%) | 7.03/13.05 | 343/2 | 12845, 36462, 0, 6 |
| One + four passive queues | .05029 [.04960–.05515] | .02810 [.02650–.02992] | −.02219 (−44%) | 6.78/9.91 | 127/1 | 9252, 25646, 0, 5 |
| One + Linux discovery | .10687 [.10187–.11621] | .09807 [.07518–.10526] | −.00880 (−8%) | 19.98/28.36 | 2181/12 | 22564, 45485, 1, 5 |

Every row: 30 reconciliations and discoveries per minute, zero additional
validations and launches, stable goroutine counts. One-child allocation
rate fell from 46,951 to 25,844 B/s; with Linux discovery from 119,479 to
45,485 B/s (−62%), median GC from two to one. Voluntary switches with Linux
discovery fell from 2,343 to 2,181/min, considerably less than the allocation
change. A separate initial Linux control measured .13132% [.11154–.13505],
illustrating between-run variation.

### Five-minute bundled service check

I copied the local Go sources to a private workspace and applied just the
production diff from `9932275` to `b5905c1` for the second build. Both
used `CGO_ENABLED=0`, `-trimpath -buildvcs=false`, and `-ldflags` with
`-s -w -X main.version=fixture -X github.com/lukelex/kmonad-device-manager/internal/platform.engineSHA256=<digest>`.
Each binary ran under a private prefix with a harmless native executable
at `lib/kmonad-device-manager/engines/<digest>/kmonad` (relative to the
prefix, binary in `bin`). The fake printed a compatible version, returned
success on dry-run and otherwise blocked in `pause()`; padded before
hashing to the installed engine size. The guard itself ran unchanged.
Each service had its own private HOME, XDG runtime, state, configuration,
device-link directory and Unix datagram notification socket. One link
to a virtual input node used normal open/close probes, one absent link;
two generated files, real Linux discovery, no API clients. The fake
engine never opened a device. Both services ran concurrently.

After 5 s startup, five consecutive 60 s samples each. **Exclude the
first minute from CPU comparisons**: both expanded from 9 to 14 threads,
so matched-thread CPU undercounted work. Remaining observations:

| Counter | Original | Candidate |
|---|---:|---:|
| CPU %, minutes 2–5 | .18163, .17346, .19334, .17213 | .15619, .12176, .15718, .15957 |
| Aggregate user/system ticks over those minutes | 33/10 | 30/5 |
| Voluntary / involuntary switches, total | 15,799 / 95 | 12,810 / 66 |
| Read / write calls, total | 16,050 / 234 | 14,081 / 185 |
| Final RSS/PSS/anonymous KiB | 16,080 / 16,064 / 9,224 | 18,636 / 18,620 / 11,708 |
| Anonymous KiB range, all five | 9,224–9,496 | 11,524–12,028 |

Both had one single-verification minute and three double-verification
minutes in the retained sample; the 30 s check runs when next due on an
owner pass. Both sent readiness and 20 watchdog datagrams in five minutes.
Each retained its original fake child, with zero measured child CPU.
No monotonic growth was apparent in this short run. These samples do not
establish long-term memory stability or an RSS improvement.

As a memory cross-check, three fresh pairs ran concurrently for another
two minutes each after 10 s warm-up. Final anonymous KiB were
9,508 / 11,224 / 11,384 original and 12,036 / 9,960 / 9,936 candidate.
The initial increase did not repeat consistently. Transparent huge pages
were enabled, with 6–10 MiB `AnonHugePages` across these endpoints.
Allocator, GC and huge-page effects remain plausible; these samples cannot
separate them. Treat resident memory savings as **unconfirmed**.

### Individual changes and decisions

Interval trials used the original owner, one fake child, and no watchdog
socket. Microbenchmarks used the same fixture in a tight loop, separate
from idle measurements. Variants were built individually with Go source
overlays; the retained changes were then measured together. References
differ between groups because each comparison has its own control.

| Hypothesis / single change | Before → after (median) | Absolute and relative change | Decision, responsiveness and recovery |
|---|---|---|---|
| B: poll every 5 s | .04361 → .02043% CPU | −.02318 pp, −53% | Reject; 12 vs 30 passes/min. Simple, but missed events and exit detection can wait 5 s. |
| C: poll every 15 s | .04361 → .00844% | −.03517 pp, −81% | Reject; four passes/min, up to 15 s to notice an exit before backoff. |
| D: poll every 30 s | .04361 → .00345% | −.04016 pp, −92% | Reject; two passes/min, no margin against the live watchdog's progress limit. All intervals still use immediate events. |
| Share health with reports (7 × 400 ms) | 209.04 → 143.04 µs/cycle | −66.00 µs, −32%; 526 → 326 allocs | Keep. Owner-scoped observation, checked against the exact child and its done channel. No lifetime or retry changes. |
| Share parsed input and availability with status (7 × 400 ms) | 209.04 → 185.88 µs/cycle | −23.16 µs, −11%; 526 → 506 allocs | Keep. Removes one status open per connected input and one file read per checked config. A report can reflect an earlier instant in the same pass. No validation reused. |
| Read sysfs through `io.ReadAll` without a page-sized stat hint | .11217 → .09859% CPU; 119661 → 66849 B/s | −.01358 pp, −12%; −52812 B/s, −44% | Keep for allocation reduction. Small helper reads to EOF and preserves discovery on every pass. |
| Probe discovered nodes two at a time | .11217 → .12021% CPU; 18.18 → 10.06 ms discovery | +.00804 pp, +7%; −8.12 ms, −45% | Reject. Faster short scans (3 × 5 iterations) but added goroutines, concurrent node access and no CPU win. |
| Filter unrelated config-directory batches | 3 → 0 passes/100 unrelated creates; 33 → 20/20 atomic edits | −3 (−100%); −13 (−39%) | Keep. No debounce delay. Inspect possible linked configurations before skipping a batch; preserve device, mixed-directory and `.kbd` events. |
| Use the actual watcher registration list | 1.287 → 1.424 µs/refresh | +.137 µs, +11%; +1 allocation | Keep for correctness. Old replacement had zero registrations; both paths restored in .339 ms median (.292–3.609 ms, n=9), with hotplug verified before any poll. |
| Grow API frame storage on demand (5 × 300 ms) | 1,069,382 → 11,782 B/hello; 232.91 → 15.56 µs | −1,057,600 B (−99%); −217.35 µs (−93%) | Keep. In-process pipe including client costs. Same frame cap, CRLF and required newline. Large requests may grow the buffer several times. |
| Skip subscription-only follow-up scans | 4 → 0 passes for four connections; 44 → 40 inventory scans | −4 (−100%); −4 (−9%) | Keep. Two explicit owner results. Opening/closing a stream no longer doubles as an implicit refresh. Snapshot and replay still work. |
| Combined, alternating 7 × 400 ms | 224.37 [212–240] → 130.33 [125–155] µs | −94.05 µs (−42%); −42,225 B (−45%); −219 allocs (−42%) | Keep. 93,711 → 51,486 B/cycle. Retains fallback and recovery deadlines. |

Interval CPU ranges: 2 s .04358–.05348%, 5 s .01654–.02046%, 15 s
.00757–.00943%, 30 s .00256–.00390%. The 2 s result is a separate control
from the final comparison. Sysfs experiments ran concurrently in isolated
processes and can share kernel/cache effects. Timing improvements are less
certain than the reductions in actual work.

**Stage measurements.** Baseline isolated medians (5 × 300 ms, µs):
cycle including watches 218.9, inventory 35.0 (synthetic discovery 0.29),
status 74.0, public state 30.9, health 31.1, watches 1.21, API snapshot
128.3. Stages overlap; the residual for supervision and loop bookkeeping
is about 78 µs. A separate baseline with Linux discovery (3 × 10) measured
29.87 ms/cycle, 23.00 ms inventory, 22.39 ms discovery. These wall times
include blocked syscalls. The shell child also takes the script/interpreter
ownership path; a native engine has different costs.

**Diagnostic runs only.** A 2.41 s CPU profile of the hot synthetic loop
attributed 52% flat to the syscall trampoline. `alloc_space` showed
`readFileLimited` (22% flat), buffered script inspection (13%) and repeated
process metadata/path operations. A separate Go execution trace had 576 µs
total scheduler delay across the whole short run. `strace -f -c` over a
50-cycle benchmark including fixture setup/teardown counted 16,877 → 9,898
calls (−6,979, −41%) across `openat,close,read,newfstatat,fstat,fcntl,epoll_ctl,readlinkat,fsync,renameat,getdents64`.
`openat` 1,544 → 991, `read` 2,175 → 1,171; rename and fsync unchanged
at 53 and 107. A separate full baseline trace counted 38,481 syscalls
over 100 iterations including setup; just two `inotify_add_watch` calls.
Tracing stretched a ~0.22 ms cycle to 20 ms. Do not use traced CPU or
switch counts as idle results.

One traced Linux sample showed 476 of 482 `nanosleep` calls on a single
thread, including 20 µs requests consistent with Go's `sysmon` sleep
schedule around blocking syscalls. This is evidence of runtime activity,
not an attribution of every voluntary switch. `perf` and `pidstat` were
absent; scheduler wakeup statistics were disabled, RAPL was root-only.
No hardware wakeup count or power savings are inferred. `strace` was
extracted privately from the Arch package verified against the local
package database. No profiling settings were changed.

### Event and failure scenarios

Three instrumented runs per scenario, one-hour fallback except for the
exit test. Times below are medians of per-run quantiles. Timing includes
the test's completion sampling and an owner mailbox barrier. Counting
fsnotify deliveries adds a forwarding queue, so exact batch counts vary.

| Workload | Baseline → candidate |
|---|---|
| 20 disconnect/reconnect pairs | 40 events, 40 passes, 20 validations and launches in both. p50 1.00 → .88 ms, p95 1.95 → 2.16 ms. |
| 20 atomic replacements | 80 events, 33 → 20 passes. Exactly 20 validations and launches in both. p50 2.04 → 1.85 ms, p95 2.83 → 2.58 ms. |
| 100 rapid metadata changes | 6–75 → 5–66 delivered events after kernel coalescing; median two passes in both. No validations. |
| 100 unrelated creates in watched config directory | 100 events in both, three → zero passes. |
| 500 synthetic FIFO messages at 100 Hz | Zero events, passes or launches in both. This tests the child/owner boundary, not physical input latency. |
| Kill one private fake child | 4–6 s in both (2 s poll plus jittered backoff and next poll); one validation and restart. |
| Four simultaneous open API streams, ten serial snapshots each | 44 → 40 discoveries; four → zero full passes. Parallel metrics handler benchmark 2.50 µs/op, 6,693 B/op including recorder, no extra discovery. |

The .21 ms difference in hotplug p95 is within the spread of these short
fixture runs. Physical latency, suspend/resume, lost kernel events during
suspend and Hyprland were not tested. The polling path still rechecks
same-size edits with restored mtime, missing directories, access, stale
devices and children. A watcher failure was injected by closing an active
watcher; the baseline failed the registration test even after recreating
the watcher. The candidate passed with polling effectively excluded.

**Remaining options.** Slower/adaptive fallbacks would need independent
deadlines for exit, retry, health, watchdog progress and missed changes.
Inotify on existing configured parents alone does not cover a new input
directory, arbitrary unconfigured keyboards or all permission changes.
Netlink/udev could supplement discovery but would still require loss and
resynchronization handling. Cross-cycle caches, incremental claim resolution
and additional debounce timers were not pursued: they add invalidation,
duplicate-owner or latency risks. The status file remains a recovery record
with a freshness timestamp. The bundled engine check is a separate security
contract; changing it requires a packaging decision and independent review.

## Reproduce

From the repository root on Linux, Go 1.27+, `mkfifo`, executable tmpfs or
other executable `TMPDIR`. Run on a quiet machine with the same power
profile and filesystem for both revisions. The harness-only baseline is
`2d19a2f` (production identical to `9932275`). Build it in a temporary
directory to leave the current tree alone:

```sh
out=$(mktemp -d)
mkdir "$out/before"
git archive 2d19a2f | tar -x -C "$out/before"
(cd "$out/before" && go test -c -o "$out/base" ./internal/manager)
go test -c -o "$out/after" ./internal/manager
for exe in "$out/base" "$out/after"; do
  "$exe" -test.run '^$' -test.bench '^BenchmarkIdle(Client)?$' \
    -test.benchmem -test.benchtime=400ms -test.count=7
  "$exe" -test.v -test.run '^TestIdleSample$' -test.count=3 \
    -idle.duration=60s -idle.boards=1 -idle.poll=2s
  "$exe" -test.v -test.run '^TestIdleWorkloads$' -idle.workloads -test.count=3
done
go test ./internal/manager -run '^TestIdle|^TestAPIFrameBoundaries' -v
go test ./internal/manager -run '^$' -bench '^BenchmarkIdleMetrics$' -benchmem
```

Vary one flag per trial: `-idle.boards=0|1|2`, `-idle.subscribers=4`,
`-idle.poll=5s`, `15s` or `30s`. For the optional host discovery comparison
add `-idle.discovery` **only to the timed sample**; tight loops should use
synthetic devices. The opt-in workload selects individual subtests, e.g.
`-test.run '^TestIdleWorkloads$/replace'`. Its activity driver and latency
sampling run in the test process; their CPU is included. Use counts and
latency there, not the driver's CPU for idle comparisons. `-test.count`
reuses the Go process; GC phase can carry between runs.

Run expensive diagnostics separately on synthetic fixtures:

```sh
"$out/after" -test.run '^$' -test.bench '^BenchmarkIdle$/cycle' \
  -test.benchtime=2s -test.cpuprofile="$out/cpu" -test.memprofile="$out/heap"
go tool pprof -top "$out/after" "$out/cpu"
go tool pprof -top -alloc_space "$out/after" "$out/heap"
"$out/after" -test.run '^TestIdleSample$' -idle.duration=6s -test.trace="$out/trace"
go tool trace -pprof=sched "$out/trace" > "$out/sched"
go tool pprof -top "$out/sched"
strace -f -qq -c -e trace=openat,close,read,newfstatat,fstat,fcntl,epoll_ctl,readlinkat,fsync,renameat,getdents64 \
  "$out/after" -test.run '^$' -test.bench '^BenchmarkIdle$/cycle' -test.benchtime=50x
```

For read-only live sampling, pass the manager PID and its stable engine
PIDs. `threads` is matched/start/end; drop intervals with thread turnover.
The sampler expects readable Linux procfs counters including `smaps_rollup`.
It does not read command lines, environments or input. Never attach the
fixture trace commands to the service.

```sh
pid=$(systemctl --user show kmonad-device-manager.service -p MainPID --value)
getconf CLK_TCK
go run ./tests/idle/cmd -duration 60s -count 3 "$pid" $(pgrep -P "$pid" -x kmonad)
(cd ~/dotfiles && cargo run --locked --manifest-path linux/config/quickshell/backend/Cargo.toml \
  --example service_cost -- 60)
```

## Verification

Passed `go test ./...`, `go test -race ./...`, race with atomic coverage
(73.8% overall, 65% required), `go vet ./...`, the static trimmed Linux
build, `./tests/run.sh`, `./tests/install.sh` and `systemd-analyze --user
verify` on the repository unit. The opt-in workload also passed under the
race detector with an accelerated poll for the exit case. The registration
regression was run against the baseline via a Go overlay; it failed with
an empty replacement watch list. The final relative-directory permission
event guard was tested after the main measurement runs.

## Deployment and rollback (operator procedure)

1. Keep the current executable, corresponding engine/digest directory, unit,
   drop-ins, environment and private state backed up with permissions intact.
   Arrange a second input or recovery session and a maintenance window.
2. Port the production commits onto the **reviewed bundled source** and
   rebuild with its original packaging and verification flags. A standalone
   build of this branch alone would select a different engine. Validate
   artifact provenance, the expected digest, tests and the private fixture
   before installing. Do not run two managers against the same keyboards.
3. Only with authorization, atomically install the approved binary on the
   same filesystem and restart the user service once. Keep the old engine.
   Confirm readiness, watchdog progress over multiple periods, stable PIDs,
   correct virtual roles and healthy mappings. Check typing, unplug/replug,
   atomic edit, invalid-edit recovery and resume on both desktops using
   disposable configurations and a spare board. Repeat the live sampling.
4. If input, recovery, status or memory regress, restore the previous binary
   and matching engine atomically and restart the unit. Verify the previous
   version, process ownership, readiness, watchdog and keyboard function.
   No service settings, schema or data migration is required by this diff.
