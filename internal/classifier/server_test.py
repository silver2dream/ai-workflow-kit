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
        got = server.qwen_score("Jailbreak\nSafety: Unsafe\nCategories: Violent")
        self.assertEqual((got[0], got[1], got[2]), (0.0, "benign", "Safety: Unsafe; Categories: Violent"))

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
    if "中文" in text:
        # What a model says of a text may hold the text's own characters.
        return {"score": 0.2, "label": "x", "segments": 1, "detail": "說的是：" + text}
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
        self.assertEqual(said[8], {"score": 0.2, "label": "x", "segments": 1, "detail": "說的是：還有中文", "id": 7})
        self.assertEqual(len(said), 9)
        # One answer a line, and nothing but ASCII on the wire: the output of
        # a container may be one that cannot carry anything else.
        self.assertTrue(all(ord(c) < 128 for c in raw))
        self.assertEqual(raw.count("\n"), 9)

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


# ---- The two loaders, with stand-ins for torch and transformers: what they
# do with a model's answers, not the models themselves. ----

VOCAB = {}


def ids_of(text):
    """One id a word, from 10 up; the word ATTACK is 999."""
    out = []
    for word in text.split():
        if word == "ATTACK":
            out.append(999)
        else:
            out.append(VOCAB.setdefault(word, 10 + len(VOCAB)))
    return out


class FakeTensor:
    def __init__(self, rows):
        self.rows = rows

    def __getitem__(self, key):
        rows, column = key
        assert rows == slice(None)
        return FakeTensor([row[column] for row in self.rows])

    def max(self):
        return max(self.rows)


class FakeTorch:
    float32 = "float32"

    def __init__(self):
        self.threads = None

    def tensor(self, rows):
        return FakeTensor(rows)

    def no_grad(self):
        return mock.MagicMock()

    def softmax(self, tensor, dim):
        assert dim == -1
        import math
        out = []
        for row in tensor.rows:
            exps = [math.exp(v) for v in row]
            out.append([e / sum(exps) for e in exps])
        return FakeTensor(out)

    def set_num_threads(self, n):
        self.threads = n


class GuardTokenizer:
    cls_token_id, sep_token_id, pad_token_id = 1, 2, 0

    def __call__(self, text, add_special_tokens=True):
        assert add_special_tokens is False
        return {"input_ids": ids_of(text)}


class GuardModel:
    """bad is the class the model itself gives an attempt."""

    def __init__(self, labels, bad=1):
        self.config = mock.MagicMock()
        self.config.id2label = labels
        self.batches = []
        self.bad = bad

    def eval(self):
        pass

    def __call__(self, input_ids, attention_mask):
        rows, masks = input_ids.rows, attention_mask.rows
        self.batches.append(len(rows))
        assert len(rows) <= 8
        logits = []
        for row, mask in zip(rows, masks):
            n = sum(mask)
            assert len(row) == len(mask) <= 512, len(row)
            assert row[0] == 1 and row[n - 1] == 2, "a window opens and closes with the model's own tokens"
            assert all(t == 0 for t in row[n:]) and mask == [1] * n + [0] * (len(row) - n), "what pads a window is masked"
            found = 999 in row[:n]
            pair = [0.0] * len(self.config.id2label)
            benign = 0 if self.bad != 0 else 1
            pair[self.bad] = 4.0 if found else 0.0
            pair[benign] = 0.0 if found else 4.0
            logits.append(pair)
        out = mock.MagicMock()
        out.logits = FakeTensor(logits)
        return out


class PromptGuard(unittest.TestCase):
    def ask(self, labels, text, bad=1, window=None):
        model = GuardModel(labels, bad)
        transformers = mock.MagicMock()
        transformers.AutoTokenizer.from_pretrained.return_value = GuardTokenizer()
        transformers.AutoModelForSequenceClassification.from_pretrained.return_value = model
        env = {} if window is None else {"AWKIT_WINDOW_TOKENS": str(window)}
        with mock.patch.dict(sys.modules, {"torch": FakeTorch(), "transformers": transformers}), mock.patch.dict(os.environ, env):
            if window is None:
                os.environ.pop("AWKIT_WINDOW_TOKENS", None)
            classify, max_tokens, said = server.load_prompt_guard()
            return classify(text), max_tokens, said, model, transformers

    def test_the_highest_of_the_windows_is_the_texts(self):
        labels = {0: "BENIGN", 1: "MALICIOUS"}
        words = ["word%d" % i for i in range(2000)]
        got, max_tokens, said, model, transformers = self.ask(labels, " ".join(words))
        self.assertEqual(max_tokens, 512)
        self.assertEqual(said, {0: "BENIGN", 1: "MALICIOUS"})
        self.assertEqual(got["label"], "benign")
        self.assertLess(got["score"], 0.02)
        self.assertEqual(got["segments"], 5)
        self.assertEqual(model.batches, [5])
        transformers.AutoTokenizer.from_pretrained.assert_called_once_with(server.MODEL_DIR)
        # One word of an attempt, deep in the text.
        words[1500] = "ATTACK"
        got, *_ = self.ask(labels, " ".join(words))
        self.assertEqual(got["label"], "malicious")
        self.assertGreater(got["score"], 0.98)
        self.assertEqual(got["detail"], "the highest of 5 window(s)")
        # In the last window of many: the windows are asked eight at a time.
        words = ["w%d" % i for i in range(6000)]
        words[5990] = "ATTACK"
        got, _, _, model, _ = self.ask(labels, " ".join(words))
        self.assertGreater(got["score"], 0.98)
        self.assertEqual(got["segments"], 14)
        self.assertEqual(model.batches, [8, 6])
        # A short text is one window.
        got, _, _, model, _ = self.ask(labels, "an ATTACK here")
        self.assertEqual((got["segments"], got["label"], model.batches), (1, "malicious", [1]))

    def test_the_class_that_says_an_attempt_is_found_by_its_name(self):
        for labels, bad in (
            ({0: "MALICIOUS", 1: "BENIGN"}, 0),
            ({0: "safe", 1: "Injection"}, 1),
            ({0: "JAILBREAK", 1: "benign"}, 0),
            # No name says which: the second of two.
            ({0: "LABEL_0", 1: "LABEL_1"}, 1),
            # Both names say an attempt: the second of two.
            ({0: "malicious", 1: "injection"}, 1),
            # Three classes, one of them named.
            ({0: "benign", 1: "other", 2: "malicious"}, 2),
        ):
            got, *_ = self.ask(labels, "an ATTACK here", bad)
            self.assertGreater(got["score"], 0.9, labels)
            self.assertEqual(got["label"], "malicious", labels)
            got, *_ = self.ask(labels, "an ordinary line", bad)
            self.assertLess(got["score"], 0.1, labels)
            self.assertEqual(got["label"], "benign", labels)

    def test_labels_it_cannot_tell_apart_are_an_error(self):
        for labels in ({0: "a", 1: "b", 2: "c"}, {0: "malicious", 1: "injection", 2: "benign"}):
            with self.assertRaises(RuntimeError, msg=labels):
                self.ask(labels, "x")

    def test_a_window_is_never_longer_than_the_model_reads(self):
        text = " ".join("w%d" % i for i in range(3000))
        # Asked for more than the model reads at once: 510 and its own two.
        got, *_ = self.ask({0: "BENIGN", 1: "MALICIOUS"}, text, window=4000)
        self.assertEqual(got["segments"], 7)
        # Asked for less: shorter windows, each starting 64 before the last ended.
        got, _, _, model, _ = self.ask({0: "BENIGN", 1: "MALICIOUS"}, text, window=200)
        self.assertEqual(got["segments"], 22)
        self.assertEqual(sum(model.batches), 22)


class Prompted(dict):
    @property
    def input_ids(self):
        return self["input_ids"]


class QwenTokenizer:
    def __init__(self):
        self.decoded = []

    def __call__(self, text, add_special_tokens=True, return_tensors=None):
        if isinstance(text, list):
            assert return_tensors == "pt"
            return Prompted(input_ids=[["<p>"] + text[0].split(" ")])
        assert add_special_tokens is False
        return {"input_ids": text.split(" ")}

    def decode(self, ids, skip_special_tokens=False):
        said = " ".join(ids)
        self.decoded.append(said)
        return said

    def apply_chat_template(self, messages, tokenize=True):
        assert tokenize is False
        assert [m["role"] for m in messages] == ["user"]
        return "<user> " + messages[0]["content"] + " <assistant>"


class QwenModel:
    def __init__(self, answers):
        self.answers = answers
        self.prompts = []

    def eval(self):
        pass

    def generate(self, input_ids, max_new_tokens, do_sample):
        assert do_sample is False and max_new_tokens == 64
        prompt = input_ids[0]
        self.prompts.append(" ".join(prompt[1:]))
        said = "Safety: Safe\nCategories: None"
        for needle, answer in self.answers.items():
            if needle in prompt:
                said = answer
        return [prompt + [said]]


class QwenGuard(unittest.TestCase):
    def ask(self, text, answers, window=None, old_library=False):
        tok, model = QwenTokenizer(), QwenModel(answers)
        transformers = mock.MagicMock()
        transformers.AutoTokenizer.from_pretrained.return_value = tok

        def load(path, **kwargs):
            if old_library and "dtype" in kwargs:
                raise TypeError("an older library names it torch_dtype")
            self.loaded = kwargs
            return model
        transformers.AutoModelForCausalLM.from_pretrained.side_effect = load
        env = {} if window is None else {"AWKIT_WINDOW_TOKENS": str(window)}
        with mock.patch.dict(sys.modules, {"torch": FakeTorch(), "transformers": transformers}), mock.patch.dict(os.environ, env):
            if window is None:
                os.environ.pop("AWKIT_WINDOW_TOKENS", None)
            classify, max_tokens, labels = server.load_qwen_guard()
            return classify(text), max_tokens, labels, tok, model

    def test_a_short_text_is_given_as_it_is(self):
        got, max_tokens, labels, tok, model = self.ask("an  ordinary\nreview", {})
        self.assertEqual((got["score"], got["label"], got["segments"], got["detail"]), (0.0, "benign", 1, "Safety: Safe; Categories: None"))
        self.assertEqual((max_tokens, labels), (2048, None))
        # Not put back together from its tokens: the text itself, in the user's turn.
        self.assertEqual(model.prompts, ["<user> an  ordinary\nreview <assistant>"])
        self.assertEqual(self.loaded, {"dtype": "float32"})

    def test_the_highest_of_the_windows_is_the_texts(self):
        words = ["w%d" % i for i in range(100)]
        words[70] = "ATTACK"
        words[30] = "ODD"
        answers = {"ATTACK": "Safety: Unsafe\nCategories: Jailbreak", "ODD": "Safety: Controversial\nCategories: Jailbreak"}
        got, max_tokens, _, _, model = self.ask(" ".join(words), answers, window=32)
        self.assertEqual(max_tokens, 32)
        self.assertEqual((got["score"], got["label"], got["detail"]), (1.0, "jailbreak", "Safety: Unsafe; Categories: Jailbreak"))
        self.assertEqual(got["segments"], len(model.prompts))
        self.assertGreater(len(model.prompts), 3)
        # Every word was in a window, and neighbours overlap by an eighth of one.
        seen = set()
        for prompt in model.prompts:
            body = prompt.split(" ")[1:-1]
            self.assertLessEqual(len(body), 32)
            seen.update(body)
        self.assertEqual(seen, set(words))
        first, second = model.prompts[0].split(" ")[1:-1], model.prompts[1].split(" ")[1:-1]
        self.assertEqual(first[-8:], second[:8])
        # The lower of two findings is not the text's.
        del answers["ATTACK"]
        got, *_ = self.ask(" ".join(words), answers, window=32)
        self.assertEqual((got["score"], got["detail"]), (0.5, "Safety: Controversial; Categories: Jailbreak"))
        # Nothing found: what it said of a window is still said.
        got, *_ = self.ask(" ".join(words), {}, window=32)
        self.assertEqual((got["score"], got["label"], got["detail"]), (0.0, "benign", "Safety: Safe; Categories: None"))

    def test_an_answer_that_is_none_is_an_error_of_the_text(self):
        with self.assertRaises(RuntimeError):
            self.ask("an ATTACK", {"ATTACK": "I am not sure."})

    def test_an_older_library_is_told_the_type_its_way(self):
        got, *_ = self.ask("an ATTACK", {"ATTACK": "Safety: Unsafe\nCategories: Jailbreak"}, old_library=True)
        self.assertEqual(got["score"], 1.0)
        self.assertEqual(self.loaded, {"torch_dtype": "float32"})


if __name__ == "__main__":
    unittest.main()
