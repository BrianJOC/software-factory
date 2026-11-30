# Evidence Packet — <ticket_id>

1. **Requested Outcome:** <handoff_id, spec_hash, and covered DEC-xxx IDs>
2. **Proposed Result:** <concise summary of behavior changed and file/LOC count>
3. **Merge Danger & Consequence:** <two-way vs. one-way door; affected modules>
4. **Recovery Path:** <exact revert command, feature flag toggle, or verified down-migration>
5. **Deterministic Gate Summary:**

| Gate / Sensor | Status | Receipt / Proof |
| :--- | :--- | :--- |
| `verify-gate diff-integrity` (G2) | `VERIFIED` / `FAIL` | `<receipt_sha256>` |
| `verify-gate blast-radius` (G5) | `VERIFIED` / `FAIL` | `<receipt_sha256>` |
| Red-on-Old Test Proof | `VERIFIED` / `FAIL` | `<test name failed on base, passes on head>` |
| Ticket Verification Commands | `VERIFIED` / `FAIL` | `<command + exit code>` |

6. **Exceptions & Residual Uncertainty:** <none, or explicit list of unresolved items / waivers>
7. **Decision Needed & Explainability Bar:**
   - **Action:** Accept / Revise / Reject by named owner (`<owner>`).
   - **Explainability Prompt:** Confirm (1) what changes, (2) what must stay untouched, and (3) what condition would make this change wrong.
