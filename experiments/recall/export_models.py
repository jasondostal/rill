"""One-off local export. No downloads and no runtime dependency on Torch."""

import argparse
from pathlib import Path
from tempfile import TemporaryDirectory

import numpy as np
import onnxruntime as ort
import torch
from onnxruntime.quantization import QuantType, quantize_dynamic
from transformers import AutoModel, AutoModelForSequenceClassification, AutoTokenizer


class Model(torch.nn.Module):
    def __init__(self, folder, ranking):
        super().__init__()
        self.ranking = ranking
        factory = AutoModelForSequenceClassification if ranking else AutoModel
        self.bert = factory.from_pretrained(
            folder,
            local_files_only=True,
            attn_implementation="eager",
            use_safetensors=True,
            trust_remote_code=False,
        )

    def forward(self, ids, mask, types):
        hidden = self.bert(input_ids=ids, attention_mask=mask, token_type_ids=types)[0]
        if self.ranking:
            return hidden.flatten()
        # The cached sentence model uses attention-masked mean pooling and L2 normalization.
        weighted = hidden * mask.unsqueeze(-1)
        return torch.nn.functional.normalize(weighted.sum(1), p=2, dim=1)


def batch(tokenizer, ranking, texts):
    params = dict(padding=True, return_tensors="pt")
    v = (
        tokenizer(["favorite color"] * len(texts), texts, **params)
        if ranking
        else tokenizer(texts, **params)
    )
    return v["input_ids"], v["attention_mask"], v["token_type_ids"]


def convert(source, dest, ranking):
    tokenizer = AutoTokenizer.from_pretrained(
        source, local_files_only=True, trust_remote_code=False
    )
    wrapper = Model(source, ranking).eval()
    name = "rank" if ranking else "embed"
    output = dest / (name + ".onnx")
    if output.exists():
        raise FileExistsError(output)
    inp = ["ids", "mask", "types"]
    with TemporaryDirectory() as tmp, torch.no_grad():
        graph = Path(tmp) / "model.onnx"
        torch.onnx.export(
            wrapper,
            batch(tokenizer, ranking, ["red", "my favorite color was green"]),
            graph,
            dynamo=False,
            opset_version=17,
            input_names=inp,
            output_names=["output"],
            dynamic_axes={
                **{k: {0: "batch", 1: "length"} for k in inp},
                "output": {0: "batch"},
            },
        )
        quant = Path(tmp) / "small.onnx"
        quantize_dynamic(graph, quant, weight_type=QuantType.QUInt8, per_channel=True)
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = 2
        runner = ort.InferenceSession(
            str(quant), opts, providers=["CPUExecutionProvider"]
        )
        for samples in [
            ["Dark green is my current favorite color."],
            ["new", "old", "neutral " * 83],
        ]:
            args = batch(tokenizer, ranking, samples)
            ref = wrapper(*args).numpy()
            got = runner.run(None, dict(zip(inp, [a.numpy() for a in args])))[0]
            error = (
                abs(got - ref).max() if ranking else 1 - (ref * got).sum(axis=1).min()
            )
            if not np.isfinite(error) or error > (1.5 if ranking else 0.08):
                raise ValueError(f"{name} export drift {error}")
            print(
                name, "max score change" if ranking else "max cosine loss", float(error)
            )
        tokenizer.backend_tokenizer.save(str(dest / (name + ".json")))
        output.write_bytes(quant.read_bytes())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sentence", type=Path)
    parser.add_argument("cross", type=Path)
    parser.add_argument("dest", type=Path)
    args = parser.parse_args()
    torch.set_num_threads(2)
    args.dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    convert(args.sentence, args.dest, False)
    convert(args.cross, args.dest, True)
