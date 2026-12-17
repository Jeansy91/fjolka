"""Model download, verification and loading."""

from __future__ import annotations

import hashlib
import logging
import os
import threading
import time
import urllib.request

from .config import Config

log = logging.getLogger("retouch.model")


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def ensure_model(cfg: Config) -> str:
    """Make sure a verified model file exists and return its path. Blocks."""
    os.makedirs(cfg.model_dir, exist_ok=True)
    path = cfg.model_path
    if os.path.exists(path):
        if not cfg.model_sha256 or sha256_file(path) == cfg.model_sha256:
            return path
        log.warning("model file has the wrong checksum, downloading again")
        os.remove(path)
    part = path + ".part"
    log.info("downloading model from %s", cfg.model_url)
    req = urllib.request.Request(cfg.model_url, headers={"User-Agent": "fjolka-retouch"})
    h = hashlib.sha256()
    with urllib.request.urlopen(req, timeout=60) as resp, open(part, "wb") as out:
        while chunk := resp.read(1 << 20):
            h.update(chunk)
            out.write(chunk)
    if cfg.model_sha256 and h.hexdigest() != cfg.model_sha256:
        os.remove(part)
        raise RuntimeError(f"model checksum mismatch: got {h.hexdigest()}")
    os.replace(part, path)
    return path


class Engine:
    """Holds the ONNX session. `ready` flips once the model is loaded."""

    def __init__(self, cfg: Config):
        self.cfg = cfg
        self.session = None
        self.lock = threading.Lock()  # serializes inference
        self.error: str | None = None

    @property
    def ready(self) -> bool:
        return self.session is not None

    def load(self, path: str | None = None) -> None:
        import onnxruntime as ort

        path = path or self.cfg.model_path
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = self.cfg.threads
        opts.inter_op_num_threads = 1
        self.session = ort.InferenceSession(path, opts, providers=["CPUExecutionProvider"])

    def start_background(self) -> None:
        threading.Thread(target=self._run, name="model-loader", daemon=True).start()

    def _run(self) -> None:
        delay = 5.0
        while True:
            try:
                self.load(ensure_model(self.cfg))
                self.error = None
                log.info("model ready")
                return
            except Exception as e:  # noqa: BLE001 - retry on any failure
                self.error = str(e)
                log.error("model not ready: %s (retrying in %.0fs)", e, delay)
                time.sleep(delay)
                delay = min(delay * 2, 300)

    def run(self, image: "np.ndarray", mask: "np.ndarray") -> "np.ndarray":  # noqa: F821
        """image: 1x3x512x512 float32 in 0..1, mask: 1x1x512x512 float32 0/1. Returns 0..255."""
        with self.lock:
            return self.session.run(None, {"image": image, "mask": mask})[0]
