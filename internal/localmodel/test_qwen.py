"""Offline scoring tests. No MLX runtime or model weights required."""
import itertools
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).parent))
import qwen


class FocusTests(unittest.TestCase):
    def test_rotations(self):
        prior = [101, 22, -17]
        for winner in range(3):
            rows = [[prior[j] + (i == winner) for j, i in enumerate(order)]
                    for order in qwen.ROTATIONS]
            self.assertEqual(qwen.focus_choice(rows), winner)
        self.assertIsNone(qwen.focus_choice([prior] * 3))
        self.assertIsNone(qwen.focus_choice([[0, float("nan"), 1]] * 3))

    def test_content_calibration_and_permutations(self):
        class Synthetic(qwen.Qwen):
            def __init__(self):
                self.calls = 0

            def focus_logits(self, options, facts):
                self.calls += 1
                # Both candidate phrasing and the A slot have a large prior.
                return [[(20 if p == 0 else 0) + (8 if options[i] == "甲" else 0)
                         + int(options[i] == "乙" and "数据" not in facts)
                         for p, i in enumerate(order)] for order in qwen.ROTATIONS]

        requests = [({}, *qwen.focus_request({"brief": "有 2 棵工作树。",
                                            "choices": list(order)}))
                    for order in itertools.permutations("甲乙丙")]
        model = Synthetic()
        model.focus(requests)
        self.assertEqual(model.calls, 7)
        for reply, _, _ in requests:
            self.assertEqual(reply, {"text": "乙", "kind": "ranked"})

    def test_rejects_unstructured_input(self):
        for brief in ("1 /tmp/file", "1 https://example.invalid", "1\n", "没有指标"):
            self.assertIsNone(qwen.focus_request({"brief": brief, "choices": list("甲乙丙")}))
        for options in (None, {}, "甲乙丙", ["甲", "乙", "乙"], list("甲乙")):
            self.assertIsNone(qwen.focus_request({"brief": "共 3 棵。", "choices": options}))


if __name__ == "__main__":
    unittest.main()
