"""Shared helpers for CrashKV plot scripts.

Plot scripts read JSON result blobs out of the `runs/` tree (one per run)
plus the durability sweep CSV. We intentionally keep this small — no
opinionated framework, no plotting wrappers — so reviewers can read the
plot code in one sitting.
"""

from __future__ import annotations

import json
import os
from glob import glob
from typing import Iterator


def iter_run_results(runs_dir: str = "runs") -> Iterator[dict]:
    """Yield every result.json under runs_dir."""
    for path in glob(os.path.join(runs_dir, "**", "result.json"), recursive=True):
        with open(path) as f:
            try:
                yield json.load(f)
            except json.JSONDecodeError:
                continue


def ensure_dir(p: str) -> None:
    os.makedirs(p, exist_ok=True)
