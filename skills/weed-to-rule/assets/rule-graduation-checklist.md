# Weed-to-Rule Graduation Checklist

- [ ] Linked to an approved `.trellis/postmortems/<id>.yaml` or >=2 verified `verdict.json` findings.
- [ ] Diagnostic message states root cause, approved replacement, and governing constraint/ADR link.
- [ ] Persistent negative-control mutant fixture checked into the repository and executed in CI proves the graduated rule/boundary check fails on a known-bad mutant reproducing the original defect.
- [ ] Positive test and full repository check confirm zero false positives on clean code.
- [ ] Existing codebase weeds cleaned up (zero blanket suppressions added).
- [ ] Any now-redundant prose warning removed from `AGENTS.md`.
