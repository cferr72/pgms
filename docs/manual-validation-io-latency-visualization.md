# I/O latency visualization manual acceptance

Manual acceptance: **PASS** (2026-12-20, reported by the user based on
screenshots and feedback). PostgreSQL 15.20 and 18.7 were used.

- Adaptive History scaling worked on both versions, and very small positive
  latency values were visible.
- The deterministic 100 ms outlier was displayed, and toggling it off removed
  the outlier. Scale contraction after removal was not independently verified
  visually.
- No obvious regressions were observed in Sample, throughput or other charts.

The B07 suspicion that positive Sample readouts round to zero was not
reproduced in deterministic rendering tests. The tests cover zero and values
from 0.001 to 100 ms, including unavailable values.
