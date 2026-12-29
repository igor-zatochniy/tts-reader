"""Folio's offline worker. One UTF-8 JSON string in, length-prefixed PCM out."""
import json
import os
from pathlib import Path
import struct
import sys

os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["HF_HUB_DISABLE_TELEMETRY"] = "1"
pipe = sys.stdout.buffer
sys.stdout = sys.stderr  # third-party diagnostics must not enter the audio stream

import numpy as np
from supertonic import TTS

_, model_dir, language, voice, speed = sys.argv
model = TTS(model="supertonic-3", model_dir=Path(model_dir), auto_download=False,
            intra_op_num_threads=min(4, os.cpu_count() or 1))
if model.sample_rate != 44100:
    raise ValueError("Unexpected sample rate")
style = model.get_voice_style(voice_name=voice)
for line in sys.stdin.buffer:
    audio, _ = model.synthesize(text=json.loads(line), lang=language,
                                voice_style=style, speed=float(speed), total_steps=6)
    pcm = (np.clip(audio, -1, 1) * 32767).astype("<i2").tobytes()
    pipe.write(struct.pack("<I", len(pcm)))
    pipe.write(pcm)
    pipe.flush()
