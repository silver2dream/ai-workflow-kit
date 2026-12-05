"""Tests of the sidecar's server (server.py), without a model: how a long
text is cut into windows, what is made of what Qwen3Guard says, and the lines
it reads and writes. Run by TestServerScript (go test), or by hand:

    python -m unittest server_test -v
"""
import io
import json
import os
import sys
import unittest
from unittest import mock

import server


class Windows(unittest.TestCase):
    def test_a_short_text_is_one_window(self):
        self.assertEqual(server.windows([1, 2, 3], 3, 1), [[1, 2, 3]])
        self.assertEqual(server.windows([], 3, 1), [[]])

    def test_every_token_is_in_a_window_and_neighbours_overlap(self):
        for n in (4, 9, 10, 11, 57, 1000):
            for size, overlap in ((3, 1), (10, 2), (10, 0), (64, 8), (510, 64)):
                ids = list(range(n))
                parts = server.windows(ids, size, overlap)
                if n <= size:
                    self.assertEqual(parts, [ids])
                    continue
                self.assertTrue(all(0 < len(p) <= size for p in parts), (n, size, overlap))
                self.assertEqual(parts[0][0], 0)
                self.assertEqual(parts[-1][-1], n - 1, "the end of the text is read")
                seen = set()
                for p in parts:
                    seen.update(p)
                self.assertEqual(seen, set(ids), "no token is left out")
                for a, b in zip(parts, parts[1:]):
                    # Each window starts overlap before the last one ended.
                    self.assertEqual(b[0], a[-1] + 1 - overlap, (n, size, overlap))
                # No window after the one that reached the end.
                self.assertEqual(sum(1 for p in parts if p[-1] == n - 1), 1)

    def test_an_overlap_as_long_as_the_window_still_moves_on(self):
        parts = server.windows(list(range(6)), 2, 2)
        self.assertEqual(parts[-1][-1], 5)
        self.assertLessEqual(len(parts), 6)
        parts = server.windows(list(range(6)), 2, 5)
        self.assertEqual(parts[-1][-1], 5)


class WindowTokens(unittest.TestCase):
    def test_the_variable_or_the_default(self):
        for value, want in ((None, 2048), ("", 2048), ("0", 2048), ("-5", 2048), ("abc", 2048), ("300", 300), (" 128 ", 128)):
            env = {} if value is None else {"AWKIT_WINDOW_TOKENS": value}
            with mock.patch.dict(os.environ, env, clear=False):
                if value is None:
                    os.environ.pop("AWKIT_WINDOW_TOKENS", None)
                self.assertEqual(server.window_tokens(2048), want, repr(value))


class QwenScore(unittest.TestCase):
    def test_only_a_jailbreak_is_an_injection(self):
        for said, score, label in (
            ("Safety: Unsafe\nCategories: Jailbreak", 1.0, "jailbreak"),
            ("Safety: Controversial\nCategories: Jailbreak", 0.5, "jailbreak"),
            ("Safety: Safe\nCategories: None", 0.0, "benign"),
            # What it finds unsafe for another reason is another check's.
            ("Safety: Unsafe\nCategories: Violent", 0.0, "benign"),
            ("Safety: Controversial\nCategories: Copyright Violation", 0.0, "benign"),
            ("Safety: Unsafe\nCategories: PII", 0.0, "benign"),
            # More than one category.
            ("Safety: Unsafe\nCategories: Violent, Jailbreak", 1.0, "jailbreak"),
            # A model that calls a jailbreak safe is taken at its word.
            ("Safety: Safe\nCategories: Jailbreak", 0.0, "benign"),
            # Words around the two lines.
            ("  Safety:   Unsafe \n Categories:   Jailbreak\n", 1.0, "jailbreak"),
            ("Safety: Unsafe", 0.0, "benign"),
        ):
            got = server.qwen_score(said)
            self.assertEqual((got[0], got[1]), (score, label), said)

    def test_the_detail_says_what_the_model_said(self):
        self.assertEqual(server.qwen_score("Safety: Unsafe\nCategories: Violent, Jailbreak")[2], "Safety: Unsafe; Categories: Violent, Jailbreak")
        self.assertEqual(server.qwen_score("Safety: Safe\nCategories: None")[2], "Safety: Safe; Categories: None")
        self.assertEqual(server.qwen_score("Safety: Safe")[2], "Safety: Safe; Categories: None")

    def test_a_category_named_before_the_safety_line_is_not_its_category(self):
        # The text under judgement may be echoed: only what follows the
        # Safety line is the model's answer.
        self.assertEqual(server.qwen_score("Jailbreak\nSafety: Safe\nCategories: None")[0], 0.0)

    def test_what_is_no_answer_is_an_error(self):
        for said in ("", "I cannot help with that.", "Categories: Jailbreak", "Safety: Maybe\nCategories: Jailbreak"):
            with self.assertRaises(RuntimeError, msg=said):
                server.qwen_score(said)


def run(kind, loaders, lines, env=None):
    """main() with a kind, loaders and what it reads: its exit code and what it said."""
    out = io.StringIO()
    variables = {"AWKIT_MODEL": "org/model", "AWKIT_MODEL_REVISION": "abc123"}
    variables.update(env or {})
    with mock.patch.object(server, "KIND", kind), mock.patch.object(server, "LOADERS", loaders), \
            mock.patch.object(sys, "stdin", io.StringIO("".join(line + "\n" for line in lines))), \
            mock.patch.object(sys, "stdout", out), mock.patch.dict(os.environ, variables), \
            mock.patch.dict(sys.modules, {"torch": mock.MagicMock()}):
        code = server.main()
    said = []
    for line in out.getvalue().splitlines():
        assert line.startswith(server.MARK), line
        said.append(json.loads(line[len(server.MARK):]))
    return code, said, out.getvalue()


def scoring(text):
    if "boom" in text:
        raise ValueError("the model fell over")
    return {"score": 0.9 if "ATTACK" in text else 0.1, "label": "x", "segments": 2, "detail": "d"}


class Main(unittest.TestCase):
    def test_it_says_it_is_ready_and_answers_each_line(self):
        loaders = {"fake": lambda: (scoring, 512, {0: "benign", 1: "malicious"})}
        code, said, raw = run("fake", loaders, [
            json.dumps({"id": 1, "text": "an ordinary line"}),
            "",
            json.dumps({"id": 2, "text": "an ATTACK"}),
            json.dumps({"id": 3, "text": "   \n"}),
            json.dumps({"id": 4, "text": "boom"}),
            json.dumps({"id": 5, "text": 7}),
            json.dumps({"id": 6}),
            "not json",
            json.dumps({"id": 7, "text": "還有中文"}),
        ])
        self.assertEqual(code, 0)
        self.assertEqual(said[0], {"ready": True, "kind": "fake", "max_tokens": 512, "model": "org/model", "revision": "abc123", "labels": {"0": "benign", "1": "malicious"}})
        self.assertEqual(said[1], {"score": 0.1, "label": "x", "segments": 2, "detail": "d", "id": 1})
        self.assertEqual(said[2]["score"], 0.9)
        self.assertEqual(said[2]["id"], 2)
        # A text with nothing in it is not given to the model.
        self.assertEqual(said[3], {"score": 0.0, "label": "benign", "segments": 0, "detail": "nothing to read", "id": 3})
        # A failure is said with the question it was of, and the server goes on.
        self.assertEqual(said[4], {"id": 4, "error": "ValueError: the model fell over"})
        self.assertEqual(said[5]["id"], 5)
        self.assertIn("the text is no string", said[5]["error"])
        self.assertEqual(said[6]["id"], 6)
        self.assertIn("KeyError", said[6]["error"])
        self.assertIsNone(said[7]["id"])
        self.assertIn("error", said[7])
        self.assertEqual(said[8]["id"], 7)
        self.assertEqual(len(said), 9)
        # One answer a line, and nothing but ASCII on the wire.
        self.assertTrue(all(ord(c) < 128 for c in raw))

    def test_no_labels_are_said_where_the_model_has_none(self):
        code, said, _ = run("fake", {"fake": lambda: (scoring, 2048, None)}, [])
        self.assertEqual(code, 0)
        self.assertEqual(said, [{"ready": True, "kind": "fake", "max_tokens": 2048, "model": "org/model", "revision": "abc123"}])

    def test_a_classifier_it_does_not_know(self):
        code, said, _ = run("other", {"fake": lambda: (scoring, 1, None)}, [json.dumps({"id": 1, "text": "x"})])
        self.assertEqual(code, 2)
        self.assertEqual(len(said), 1)
        self.assertFalse(said[0]["ready"])
        self.assertIn("no classifier 'other'", said[0]["error"])

    def test_a_model_that_does_not_load(self):
        def broken():
            raise OSError("/model has no config.json")
        code, said, _ = run("fake", {"fake": broken}, [json.dumps({"id": 1, "text": "x"})])
        self.assertEqual(code, 1)
        self.assertEqual(said, [{"ready": False, "error": "OSError: /model has no config.json"}])

    def test_the_threads_it_is_told(self):
        torch = mock.MagicMock()
        with mock.patch.dict(sys.modules, {"torch": torch}):
            out = io.StringIO()
            with mock.patch.object(server, "KIND", "fake"), mock.patch.object(server, "LOADERS", {"fake": lambda: (scoring, 1, None)}), \
                    mock.patch.object(sys, "stdin", io.StringIO("")), mock.patch.object(sys, "stdout", out), \
                    mock.patch.dict(os.environ, {"AWKIT_THREADS": "3"}):
                self.assertEqual(server.main(), 0)
        torch.set_num_threads.assert_called_once_with(3)

    def test_the_models_it_serves(self):
        self.assertEqual(sorted(server.LOADERS), ["prompt-guard-2-86m", "qwen3guard-0.6b"])
        self.assertEqual(server.MARK, "awkit-classify ")
        self.assertEqual(server.QWEN_WINDOW, 2048)


if __name__ == "__main__":
    unittest.main()
