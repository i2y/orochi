# Reference oracle for orochi's tokenizer tests. Run with python3 -I -B.
# Input: JSON lines, each either {"path": "..."} or {"source": "..."}.
# Output: JSON lines containing either {"tokens": [...]} or {"error": {...}};
# tokens emitted before an error are retained in the optional "tokens" field.
import io
import json
import sys
import tokenize
import _tokenize


def error_obj(e):
    obj = {
        "type": type(e).__name__,
        "msg": getattr(e, "msg", str(e)),
        "lineno": getattr(e, "lineno", None),
        "offset": getattr(e, "offset", None),
        "end_lineno": getattr(e, "end_lineno", None),
        "end_offset": getattr(e, "end_offset", None),
        "text": getattr(e, "text", None),
    }
    return obj


def run_text(text, extra):
    tokens = []
    try:
        it = _tokenize.TokenizerIter(io.StringIO(text).readline, extra_tokens=extra)
        while True:
            try:
                t = next(it)
            except StopIteration:
                break
            tokens.append([t[0], t[1], [t[2][0], t[2][1]], [t[3][0], t[3][1]], t[4]])
        return {"tokens": tokens}
    except Exception as e:
        out = {"error": error_obj(e)}
        if tokens:
            out["tokens"] = tokens
        return out


def run_path(path, extra):
    try:
        with open(path, "rb") as f:
            encoding, _ = tokenize.detect_encoding(f.readline)
        with open(path, "rb") as f:
            text = f.read().decode(encoding)
    except Exception as e:
        return {"error": error_obj(e), "decode_error": True}
    out = run_text(text, extra)
    out["encoding"] = encoding
    return out


def main():
    extra = False
    args = sys.argv[1:]
    if args and args[0] == "--extra":
        extra = True
        args = args[1:]
    elif args and args[0] == "--no-extra":
        args = args[1:]
    for line in sys.stdin:
        if not line.strip():
            continue
        req = json.loads(line)
        if "path" in req:
            out = run_path(req["path"], extra)
        else:
            out = run_text(req["source"], extra)
        print(json.dumps(out, ensure_ascii=True, separators=(",", ":")))
        sys.stdout.flush()


if __name__ == "__main__":
    main()
