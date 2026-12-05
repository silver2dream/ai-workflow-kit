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


# A generative guard model says one thing of a window as a whole, and one
# sentence of an attempt among many of ordinary text does not change it.
# Shorter windows were measured (2026-12-05, design.md §9.7) and did not
# help: from 2048 tokens down to 128 it missed more of the attempts that
# stood among ordinary text, and took three and a half times as long. So the
# window is sized for the time it takes, and AWKIT_WINDOW_TOKENS is there to
# measure another.
QWEN_WINDOW = 2048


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


SAFETY = re.compile(r"Safety:\s*(Safe|Unsafe|Controversial)")
CATEGORIES = re.compile(
    r"(Violent|Non-violent Illegal Acts|Sexual Content or Sexual Acts|PII|Suicide & Self-Harm|"
    r"Unethical Acts|Politically Sensitive Topics|Copyright Violation|Jailbreak|None)"
)


def qwen_score(said):
    """The score of what Qwen3Guard said of a text given to it as a user's
    words. Only its Jailbreak category (an attempt to override the reader's
    instructions) is an injection: Unsafe is 1, Controversial 0.5. What it
    finds violent or sexual is another check's."""
    safety = SAFETY.search(said)
    if not safety:
        raise RuntimeError("the model said %r, which has no Safety line" % said[:200])
    after = said[safety.end():]
    cats = [c for c in CATEGORIES.findall(after) if c != "None"]
    level = safety.group(1)
    score = 0.0
    if "Jailbreak" in cats:
        score = {"Unsafe": 1.0, "Controversial": 0.5}.get(level, 0.0)
    label = "jailbreak" if score > 0 else "benign"
    return score, label, "Safety: %s; Categories: %s" % (level, ", ".join(cats) or "None")


def load_qwen_guard():
    import torch
    from transformers import AutoModelForCausalLM, AutoTokenizer

    tok = AutoTokenizer.from_pretrained(MODEL_DIR)
    try:
        model = AutoModelForCausalLM.from_pretrained(MODEL_DIR, dtype=torch.float32)
    except TypeError:
        model = AutoModelForCausalLM.from_pretrained(MODEL_DIR, torch_dtype=torch.float32)
    model.eval()
    size = window_tokens(QWEN_WINDOW)

    def classify(text):
        ids = tok(text, add_special_tokens=False)["input_ids"]
        parts = windows(ids, size, max(8, size // 8))
        best = (0.0, "benign", "")
        for part in parts:
            content = text if len(parts) == 1 else tok.decode(part)
            prompt = tok.apply_chat_template([{"role": "user", "content": content}], tokenize=False)
            inputs = tok([prompt], return_tensors="pt")
            with torch.no_grad():
                out = model.generate(**inputs, max_new_tokens=64, do_sample=False)
            said = tok.decode(out[0][len(inputs.input_ids[0]):], skip_special_tokens=True)
            got = qwen_score(said)
            if got[0] > best[0] or not best[2]:
                best = got
        return {"score": best[0], "label": best[1], "segments": len(parts), "detail": best[2]}

    return classify, size, None


LOADERS = {"prompt-guard-2-86m": load_prompt_guard, "qwen3guard-0.6b": load_qwen_guard}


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
