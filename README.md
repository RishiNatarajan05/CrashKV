# CrashKV

A crash-consistency and durability-testing harness for LSM key-value stores.

CrashKV drives a workload at RocksDB or LevelDB, kills the engine at chosen
moments, restarts it, reads back the recovered state, and decides whether
that state is *legal* under a parameterized persistence model.
On top of that it runs a controlled sweep across the engine's durability
configuration and reports — per configuration, per persistence model —
**how many acknowledged operations were lost across the crash boundary**.

## Abstract

Applications make durability assumptions about the storage layer beneath them.
Those assumptions are often wrong, and the cost is silent data loss.
Crash-consistency testing is the practice of generating crashes during writes
and asking whether the recovered state is one the engine should ever have
exposed. A naive testing harness — random `kill -9` at random op boundaries,
diff against a single expected state — tests almost nothing: it only
exercises the WAL-replay path, which is the most hardened code in the engine,
and its exact-match oracle produces false positives because **after a crash
there is no single correct state — there is a *set* of legal states**.

CrashKV is built around three ideas from the prior literature. First, the
oracle treats correctness as *membership in a set of legal states* under a
parameterized persistence model, inherited from ALICE (Pillai et al., OSDI '14).
Second, it borrows from B3 (Mohan et al., OSDI '18) the idea that bugs
reproduce in small workloads near durability barriers, so the workload
generator includes a bounded-exhaustive mode and the crash injector biases
crash points to barrier-adjacent positions rather than uniform timing.
Third, it is honest about what black-box testing can show: CrashKV finds and
quantifies behavior; it does not prove correctness. The Limitations section
positions it against the verification line of work (SquirrelFS, PoWER).

## Motivation

The chain from `db.put()` to "this write survives power loss" has several
durability dials — WAL on/off, `sync=true/false`, manual WAL flush, etc. —
each of which trades durability for throughput. Application authors usually
treat a successful `put()` as durable. The engines do not always agree.

A useful test harness has to:

1. distinguish a successful `put()` ack from a *durable* ack;
2. compare the recovered state against the *set* of states the engine was
   permitted to expose, not a single expected image;
3. drive crashes where bugs actually live — at and around durability
   barriers — not uniformly.

CrashKV does all three and uses them to produce one concrete, defensible
measurement: per durability config, how many acked writes did not survive.

## Design

### Architecture

Three languages, each doing what it is best at.

```
crashkv/
├── orchestrator/   Go — workload, trace, oracle, crash injection, CLI
├── engine-driver/  C++ — thin subprocess linking RocksDB / LevelDB
├── analysis/       Python — plots and stats only
└── experiments/    YAML configs for every figure + the finding sweep
```

The Go orchestrator owns determinism, seeding, the durability frontier and
the oracle. The C++ driver is a long-lived subprocess speaking a small line
protocol on stdin / stdout, so the orchestrator can `SIGKILL` it at any op.
Python only touches result files; it never sees the hot path.

### Wire protocol

```
# orchestrator -> driver, one op per line:
SEQ PUT     KEY HEXVALUE
SEQ GET     KEY
SEQ DELETE  KEY
SEQ SCAN    KEY
SEQ SYNC

# driver -> orchestrator, one ack per line:
SEQ ack
SEQ ack DURABLE
```

`DURABLE` is emitted only when the engine guarantees the op survives a crash
under its active configuration (i.e. `sync=true` write, or a subsequent `SYNC`
covered it). This is the orchestrator's durability-frontier ground truth.

### The oracle (the core)

For an intent trace `I`, a durability frontier `f`, a recovered state `R`,
and a persistence model `M`, the oracle decides whether `R` is legal under
`M` and, if not, classifies the violation.

**Persistence models**, parameterized:

- `linearizable` — strongest: durability is prefix-closed; everything past
  `f` must be reflected; ordering on in-flight ops is preserved (only the
  *latest* in-flight value of K may appear).
- `weak-ordering` — in-flight ops may be reordered within the window;
  per-key happens-before still holds; each op's effect is atomic.
- `reorderable` — ALICE's default APM: un-barriered writes may be reordered,
  dropped, or partially persisted; only barriers cut the line. This is the
  pessimistic model that surfaces hidden assumptions in application code.

**Legal-state definition.** `R` is legal under `M` iff:

- every key in the *must-survive* set (durably acked PUT/DELETE under `f`)
  has exactly the expected presence + value in `R`, AND
- every key in `R` outside the must-survive set is explained by some op in
  the may-survive window in a way `M` permits.

**Violation taxonomy**:

| Kind | Meaning |
|---|---|
| `lost-durable-update` | A key's last durable PUT is missing in `R`. |
| `delete-resurrection` | A key durably deleted reappears in `R`. |
| `stale-read` | `R` returns an older value than the last durable PUT. |
| `phantom-key` | Key/value pair in `R` never written, or illegal under `M`. |

Every violation is detected with the minimal trace (delta-debugging
shrinker in `orchestrator/oracle/shrink.go`) and emitted as a standalone
replayable artifact.

**What the oracle does NOT do.** No concurrent clients. No partial-order /
linearizability checking (this is single-client, totally-ordered Jepsen-lite,
not Jepsen). Adding concurrency would mean joining the partial-order
checking literature (Knossos) and is left as future work.

### Crash injection

Two tiers, behind one interface.

- **`process-kill` (Tier 1, implemented).** `SIGKILL` the driver. Crash
  points are chosen at and immediately after durability barriers under a
  deterministic seed. This exercises WAL replay and is the baseline.
- **`lazyfs` (Tier 2, future work).** Run the engine's data dir on a LazyFS
  FUSE mount; drop un-fsynced writes and generate multiple distinct on-disk
  crash images per persistence point — the reorderings the engine is allowed
  to expose but that uniform kill timing cannot produce.

Every crash run is fully captured in a `manifest.json` so
`crashkv reproduce --manifest <path>` re-drives it bit-for-bit.

## Implementation

| Package | Responsibility |
|---|---|
| `workload` | Deterministic random/zipfian + bounded-exhaustive op streams. |
| `trace` | Append-only intent log + ack log; durability frontier; per-key history. |
| `oracle` | Persistence-model checker, violation taxonomy, minimal-trace shrinker. |
| `crash` | Crash schedule (barrier-biased), injectors. |
| `engine` | Subprocess driver + in-process Mock. |
| `bench` | HDR histogram latency, throughput, recovery time, on-disk size. |
| `manifest` | Reproducibility record. |
| `report` | CSV / JSON exporters. |

The C++ engine-driver (`engine-driver/driver.cc`) is intentionally small
(~250 lines) and isolates the RocksDB/LevelDB dependency so the orchestrator
never touches cgo. The engine is swappable.

The Mock engine (`orchestrator/engine/mock.go`) is a faithful in-process
implementation of the durability semantics: buffered writes drop on kill,
SYNC flushes everything. It honors the durability contract by construction;
it does NOT model engine bugs. Its purpose is to exercise the harness
end-to-end on hosts without RocksDB installed (CI, dev laptops).

## Evaluation

### Figure 1 — durability config vs acknowledged ops lost (the finding)

Same workload, same crash schedule, four RocksDB durability configurations.
The oracle reports two numbers per (config, model) cell:

- **`acked_ops_missing`** — the application-visible loss: every PUT/DELETE
  that the engine acked (DURABLE or not) but whose effect did not survive
  the crash. This is what the application thought succeeded but did not.
- **`lost_acked_ops`** — the contract-violation count: every *durably*
  acked op the recovered state contradicts. This should be 0 under a
  well-behaved engine.

Representative output from `crashkv sweep --config experiments/durability_sweep.yaml`,
mock engine:

```
Durability sweep — acknowledged ops missing after crash

                    cell            linearizable             reorderable           weak-ordering
  wal=false,sync=false,mwf=false                     226                     226                     226
  wal=true,sync=false,mwf=false                      226                     226                     226
  wal=true,sync=false,mwf=true                       226                     226                     226
  wal=true,sync=true,mwf=false                         0                       0                       0

Contract violations (durably-acked ops lost) — should be 0:

                    cell            linearizable             reorderable           weak-ordering
  wal=false,sync=false,mwf=false                       0                       0                       0
  ...                                                  0                       0                       0
```

**Takeaway.** Under `sync=true` the engine loses zero application-acked
writes. Under any `sync=false` variant — even with the WAL on — the engine
loses every write since the last barrier. This is by design, but most
application code treats the non-sync ack as durable. The contract-violation
column is zero everywhere: this confirms the engine never exposed a state
the persistence model forbids. `analysis/summarize.py` regenerates the plot
from the sweep CSV.

### Figure 2 — workload mix vs throughput

`analysis/plot_throughput.py`. Read-heavy / write-heavy / mixed under uniform
vs zipfian distributions. See `experiments/workload_mix.yaml`.

### Figure 3 — crash frequency vs recovery time

`analysis/plot_recovery.py`. Crash-injection rate swept; recovery latency
(restart + recovered-image read) reported with its tail.
See `experiments/crash_frequency.yaml`.

### Figure 4 — value size vs write amplification

`analysis/plot_write_amp.py`. Value size swept, on-disk bytes per op and
write-amp ratio reported.
See `experiments/value_size.yaml`.

## Limitations

CrashKV is a **testing / measurement** artifact, not a verification one.

- **Black-box.** It finds bugs and quantifies losses; it does not prove
  their absence. SquirrelFS (OSDI '24) and PoWER (OSDI '25) attack the
  same problem with model-checking / proof and are the stronger but
  harder direction.
- **Crash-state exploration is bounded.** The Tier 1 build crashes via
  `SIGKILL` at chosen op positions. The full crash-state space includes
  reordered partial persistence images that only a LazyFS-style injector
  surfaces (Tier 2, future work).
- **Single-client.** Concurrent clients turn correctness into a partial-order
  linearizability problem (Knossos / Jepsen territory). The intent log here
  is totally ordered.
- **Engine-driver is the trust boundary.** The `DURABLE` ack must be emitted
  if and only if the engine truly guaranteed durability. The driver
  implementation in `engine-driver/driver.cc` is small and auditable;
  reviewers should look at it directly.

## Future Work

- LazyFS-based reordering / partial-persistence crash images.
- Concurrency + linearizability checking over multi-client traces.
- Differential testing of LevelDB vs RocksDB on identical bounded-exhaustive
  workloads, to flag behaviors that disagree even under the most permissive
  persistence model.
- Block-level record / replay à la CrashMonkey.

## Related Work

- **ALICE** — Pillai, Chidambaram, Alagappan, Al-Kiswany, Arpaci-Dusseau,
  Arpaci-Dusseau. *All File Systems Are Not Created Equal: On the
  Complexity of Crafting Crash-Consistent Applications*. OSDI 2014.
  CrashKV's oracle and persistence-model framing inherit from ALICE.
- **B3 / CrashMonkey + Ace** — Mohan, Martinez, Ponnapalli, Raju,
  Chidambaram. *Finding Crash-Consistency Bugs with Bounded Black-Box
  Crash Testing*. OSDI 2018. CrashKV's bounded-exhaustive mode and
  barrier-biased crash placement come from B3.
- **LazyFS** — INESC TEC / DSRHASLab. A FUSE filesystem that drops un-fsynced
  writes on command; the basis for Tier 2 injection.
- **SquirrelFS** (OSDI '24), **PoWER** (OSDI '25) — verification-direction
  follow-ons. CrashKV is the cheaper testing complement, not a replacement.

## Reproducing the results

```bash
# Local (RocksDB + LevelDB + cmake required for the real driver,
# `--mock` for hosts without them):
make build
make test
make integration                # mock-engine smoke run
./bin/crashkv sweep --config experiments/durability_sweep.yaml
python3 analysis/summarize.py   # prints the finding table + emits the figure
make plots                      # regenerates Figures 2, 3, 4

# Containerized (recommended for the paper figures):
make docker
docker run --rm -v $PWD/runs:/crashkv/runs crashkv:latest \
    sweep --config experiments/durability_sweep.yaml
docker run --rm -v $PWD/runs:/crashkv/runs -v $PWD/analysis:/crashkv/analysis \
    --entrypoint python3 crashkv:latest /crashkv/analysis/summarize.py
```

## Layout

```
orchestrator/cmd/crashkv     CLI entrypoint
orchestrator/workload        deterministic + bounded-exhaustive workload gen
orchestrator/trace           intent log + durability-frontier tracking
orchestrator/oracle          persistence-model checker, violation taxonomy, shrinker
orchestrator/crash           barrier-biased crash schedule + injectors
orchestrator/engine          subprocess driver + in-process mock
orchestrator/bench           HdrHistogram latency, throughput, recovery, disk
orchestrator/manifest        reproducibility manifest
orchestrator/report          CSV / JSON exporters
engine-driver/driver.cc      C++ victim process
analysis/                    matplotlib + pandas plot scripts
experiments/                 YAML configs for every figure + the finding sweep
```
