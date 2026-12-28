# Would `review_changes` help on pull requests?

Before building a pull-request check on `review_changes`, we replayed merged commits of Hono and Hugo with [review_prs.py](review_prs.py). We fixed these acceptance criteria before the first run. All four must hold in both repositories.

| | Criterion | Why |
| --- | --- | --- |
| 1 | A new error on at most 1 of 30 merged commits | Merged code compiles, so any error is false |
| 2 | At least 80% of forgotten files detected, also counting only those that still compile | CI already reports the ones that do not compile |
| 3 | At most 5 uses and implementations per merged commit (median), 15 at the 75th percentile | Reviewers ignore a check that lists what is fine |
| 4 | Median run of at most 120 s from a cold start | It has to finish with the rest of CI |
