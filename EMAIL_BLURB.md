# Email blurb (~150 words)

Subject: CrashKV — measuring silent data loss across RocksDB durability configs

Hi Prof. <Last name>,

I built **CrashKV**, a crash-consistency and durability-testing harness for
LSM key-value stores. It drives a deterministic workload at RocksDB or
LevelDB, `SIGKILL`s the engine at durability barriers, restarts it, and
runs a persistence-model-parameterized oracle on the recovered state.
The oracle treats correctness as membership in the set of legal states
permitted by a model — the framing from ALICE (Pillai et al., OSDI '14) —
rather than an exact-match diff, and biases crash points to fsync-adjacent
positions in the spirit of B3 (Mohan et al., OSDI '18).

The headline measurement is a controlled sweep across RocksDB durability
configs reporting how many acknowledged writes do not survive a crash per
config and per persistence model: zero under `sync=true`, hundreds under
`sync=false` and WAL-off variants on identical workloads.

I want to be upfront about scope: this is a *testing* artifact, not a
verification one — the SquirrelFS / PoWER line is the stronger but harder
direction. Repo: <link>.

— Rishi
