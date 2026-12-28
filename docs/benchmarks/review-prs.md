# Would `review_changes` help on pull requests?

Before building a pull-request check on `review_changes`, we replayed merged commits of Hono and Hugo with [review_prs.py](review_prs.py). We fixed these acceptance criteria before the first run. All four must hold in both repositories.

| | Criterion | Why |
| --- | --- | --- |
| 1 | A new error on at most 1 of 30 merged commits | Merged code compiles, so any error is false |
| 2 | At least 80% of forgotten files detected, also counting only those that still compile | CI already reports the ones that do not compile |
| 3 | At most 5 uses and implementations per merged commit (median), 15 at the 75th percentile | Reviewers ignore a check that lists what is fine |
| 4 | Median run of at most 120 s from a cold start | It has to finish with the rest of CI |

## Result (28 December 2026): not built

| | Hono | Hugo |
| --- | --- | --- |
| 1 New error on merged commits | 1/30 (a new workspace package the checkout had not installed) | 0/30 |
| 2 Forgotten files detected | 18/18 | **14/20** |
| 2 of those that still compile | 1/1 | **0/1** |
| 3 Uses and implementations, median / 75th percentile | 2 / 4 | 4 / 10 |
| 4 Median seconds | 14 | 65 (forgotten files), 32 (merged) |

Hugo missed criterion 2, so no review command or GitHub Action was released. The work is on the `feat/review-command` branch. The misses:

- A dependency upgrade in `go.mod`: `review_changes` does not look at dependency files.
- Commits that move or remove a declaration: the errors were reported at the callers, not in the forgotten file.
- A change wider than the 24 declarations one review inspects.

The trials also had very few forgotten files that still compile (one in each repository), which is the case a review would add to CI. One such case in a released version is Hugo [96777d9b](https://github.com/gohugoio/hugo/commit/96777d9b8939a2cc6a511cbdcf64d4f899e98f66): `review_changes` names the caller that [edeebf0d](https://github.com/gohugoio/hugo/commit/edeebf0d) later fixed, in its first finding.
