"""Rehearsal acceptance must account for the quieter tenant independently."""

import unittest

from drill_cluster import DrillError
from release_drill import OPERATIONS, assess_phase


def measured():
    return {
        "requests": len(OPERATIONS) * 500,
        "clientRetries": 0,
        "confirmedPerSecond": 150,
        "operations": {
            op: {
                k: {"count": n, "clientRetries": 0, "p99Ms": 10.0}
                for k, n in [("all", 500), ("drill-a", 400), ("drill-b", 100)]
            }
            for op in OPERATIONS
        },
    }


class PerformanceTests(unittest.TestCase):
    def test_quiet_tenant_p99_is_mandatory(self):
        p = measured()
        self.assertEqual(assess_phase(p, "steady", 10, None, None), {"steadyP99": True})
        p["operations"]["receipt"]["drill-b"]["p99Ms"] = 10.01
        self.assertFalse(assess_phase(p, "steady", 10, None, None)["steadyP99"])
        self.assertEqual(p["missedP99"], [{"tenant": "drill-b", "operation": "receipt", "p99Ms": 10.01}])

    def test_counts_and_retries_are_reconciled(self):
        for corrupt in (
            lambda p: p["operations"].pop("report"),
            lambda p: p["operations"]["report"].pop("drill-b"),
            lambda p: p["operations"]["authorization"]["drill-a"].update(count=399),
            lambda p: p["operations"]["receipt"]["drill-a"].update(clientRetries=1),
            lambda p: p["operations"]["intake"]["drill-a"].update(p99Ms=float("nan")),
            lambda p: p.update(clientRetries=1),
            lambda p: p.update(requests=1),
        ):
            p = measured()
            corrupt(p)
            with self.assertRaises(DrillError):
                assess_phase(p, "burst", 10, None, None)

    def test_throughput_and_retry_thresholds_are_opt_in_and_inclusive(self):
        p = measured()
        self.assertTrue(all(assess_phase(p, "burst", 10, 150, 0).values()))
        p["clientRetries"] = 1
        for key in ("all", "drill-a"):
            p["operations"]["authorization"][key]["clientRetries"] = 1
        self.assertEqual(
            assess_phase(p, "burst", 10, 151, 0),
            {"burstP99": True, "burstThroughput": False, "burstRetries": False},
        )
        self.assertTrue(all(assess_phase(p, "burst", 10, 150, 1).values()))
