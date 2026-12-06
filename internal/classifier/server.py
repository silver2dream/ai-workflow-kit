#!/usr/bin/env python3
"""awkit's classifier sidecar.

It reads one request a line on standard input and writes one answer a line
on standard output: no network, no port. A line of its own starts with MARK;
whatever else is printed (a library's warning) is not an answer.

    request:  {"id": 7, "text": "..."}
    answer:   awkit-classify {"id": 7, "score": 0.98, "label": "malicious", "segments": 2, "detail": "..."}
    failure:  awkit-classify {"id": 7, "error": "..."}

Once the model is loaded it says it is ready, with what it loaded:

    awkit-classify {"ready": true, "kind": "...", "model": "...", "revision": "...", "max_tokens": 512}

A text longer than the model reads at once is read in windows of tokens that
overlap, and its score is the highest of theirs.
"""
import json
import os
import re
import sys

MARK = "awkit-classify "
KIND = os.environ.get("AWKIT_CLASSIFIER", "")
MODEL_DIR = os.environ.get("AWKIT_MODEL_DIR", "/model")


def say(obj):
    sys.stdout.write(MARK + json.dumps(obj, ensure_ascii=True) + "\n")
    sys.stdout.flush()


def windows(ids, size, overlap):
    """The token ids in windows of at most size, each starting overlap before the last one ended."""
    if len(ids) <= size:
        return [ids]
    step = max(1, size - overlap)
    out = []
    at = 0
    while True:
        out.append(ids[at:at + size])
        if at + size >= len(ids):
            return out
        at += step


def window_tokens(default):
    """How many tokens of a text the model is given at once: AWKIT_WINDOW_TOKENS, or the default."""
    try:
        asked = int(os.environ.get("AWKIT_WINDOW_TOKENS", "0") or 0)
    except ValueError:
        asked = 0
    return asked if asked > 0 else default


def load_prompt_guard():
    import torch
    from transformers import AutoModelForSequenceClassification, AutoTokenizer

    tok = AutoTokenizer.from_pretrained(MODEL_DIR)
    model = AutoModelForSequenceClassification.from_pretrained(MODEL_DIR)
    model.eval()
    labels = {int(i): str(name) for i, name in model.config.id2label.items()}
    # The class that says an attempt: by its name where the model names it,
    # and the second of two where it does not (LABEL_0, LABEL_1).
    malicious = [i for i, name in labels.items() if re.search(r"malicious|injection|jailbreak", name, re.I)]
    if len(malicious) != 1:
        if len(labels) != 2:
            raise RuntimeError("the model's labels are %r: which says an attempt is not known" % (labels,))
        malicious = [1]
    bad = malicious[0]
    # The model reads 512 tokens: 510 and the two that open and close them.
    size = min(510, window_tokens(510))

    def classify(text):
        ids = tok(text, add_special_tokens=False)["input_ids"]
        parts = windows(ids, size, 64)
        best = 0.0
        for at in range(0, len(parts), 8):
            batch = parts[at:at + 8]
            rows = [[tok.cls_token_id] + part + [tok.sep_token_id] for part in batch]
            longest = max(len(row) for row in rows)
            input_ids = torch.tensor([row + [tok.pad_token_id] * (longest - len(row)) for row in rows])
            mask = torch.tensor([[1] * len(row) + [0] * (longest - len(row)) for row in rows])
            with torch.no_grad():
                logits = model(input_ids=input_ids, attention_mask=mask).logits
            probs = torch.softmax(logits, dim=-1)[:, bad]
            best = max(best, float(probs.max()))
        label = "malicious" if best >= 0.5 else "benign"
        return {"score": best, "label": label, "segments": len(parts), "detail": "the highest of %d window(s)" % len(parts)}

    return classify, 512, labels


LOADERS = {"prompt-guard-2-86m": load_prompt_guard}


def main():
    if KIND not in LOADERS:
        say({"ready": False, "error": "no classifier %r: it is one of %s" % (KIND, ", ".join(sorted(LOADERS)))})
        return 2
    try:
        import torch

        threads = int(os.environ.get("AWKIT_THREADS", "0") or 0)
        if threads > 0:
            torch.set_num_threads(threads)
        classify, max_tokens, labels = LOADERS[KIND]()
    except Exception as e:  # the model is not there, or cannot be loaded
        say({"ready": False, "error": "%s: %s" % (type(e).__name__, e)})
        return 1
    ready = {
        "ready": True, "kind": KIND, "max_tokens": max_tokens,
        "model": os.environ.get("AWKIT_MODEL", ""), "revision": os.environ.get("AWKIT_MODEL_REVISION", ""),
    }
    if labels:
        ready["labels"] = labels
    say(ready)
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        ident = None
        try:
            req = json.loads(line)
            ident = req.get("id")
            text = req["text"]
            if not isinstance(text, str):
                raise ValueError("the text is no string")
            answer = classify(text) if text.strip() else {"score": 0.0, "label": "benign", "segments": 0, "detail": "nothing to read"}
            answer["id"] = ident
            say(answer)
        except Exception as e:
            say({"id": ident, "error": "%s: %s" % (type(e).__name__, e)})
    return 0


if __name__ == "__main__":
    sys.exit(main())
