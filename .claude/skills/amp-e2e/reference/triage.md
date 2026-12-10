# Verdicts and triage

Record every case with `$AMP result $RD <id> <VERDICT> --step "<failing step>" --expected "<expect item>"
--actual "<what happened, with the exact error text>" --why "<why this verdict>" --evidence <paths…>`.

| Verdict | Use when |
|---|---|
| **PASS** | Every `expect` item was observed. |
| **FAIL-product** | The product misbehaves and the step was right: wrong data, error toast, 5xx, broken page, a setting not enforced, a confusing message where the case expects a clear one. **These are the bugs to fix.** |
| **FAIL-env** | The environment, not the product, caused it: an external API is down or out of quota, a tunnel died, colima ran out of memory, an image pull rate limit. Say what to fix in the setup. |
| **FAIL-step** | The case can't be done as written: the feature or label moved, a step is ambiguous, or the catalog is wrong. The fix is in the catalog. Say what you saw instead. |
| **FLAKY** | Failed once and passed on the one retry. Keep the first failure's evidence. |
| **BLOCKED** | A dependency could not be produced, even by seeding. Name the dependency and why. |
| SKIPPED-input / -flag / -mode | Recorded automatically by `next` when `needs` aren't met. |

## Deciding product vs environment vs step

1. **Reproduce once** (the retry). Same failure twice is not flaky.
2. **Look at the API response** (`read_network_requests`): a 4xx/5xx from the platform API on a valid
   request points to FAIL-product. An error from a third party (OpenAI 401/429, GitHub rate limit)
   points to FAIL-env, unless the product mishandled or mislabelled it (then it is FAIL-product,
   explained in `--why`).
3. **Look at the pods** (`diagnostics.sh $RD <id> <ns-regex>`): CrashLoop or OOM in a platform pod
   is FAIL-product if it was caused by the request, FAIL-env if the node was under pressure
   (`kubectl describe node` shows memory pressure).
4. **UI says success but the effect is missing** (for example a rate limit not enforced, a pod
   missing the env var) is FAIL-product. Write the observed effect into `--actual`.
5. **Message quality cases** (6.15, 8.8, 12.5, N.5): a raw stack trace, a bare "Something went wrong",
   or an HTTP status alone is FAIL-product.

## Writing `--actual`

Quote exact UI text and HTTP status, and name the page. Example:
`"Deploy page shows 'Liveness: off' after build #3 finished; GET /api/v1/.../deployments → 200 with livenessProbe null"`.
Never paste secrets, tokens or full payloads with keys.

## Cascades

When a failure leaves later cases without a prerequisite, those cases seed it through the API or
amctl (SKILL.md Phase 5 step 3). One real bug should give one FAIL and not twenty BLOCKED.
