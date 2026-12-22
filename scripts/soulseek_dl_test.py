#!/usr/bin/env python3
"""Regression test: daemon search payload must be JSON-safe candidate dicts."""
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import soulseek_dl as slsk


class FakeFile:
    filename = "Artist - Song.flac"
    filesize = 30_000_000
    extension = "flac"

    def get_attribute_map(self):
        return {slsk.AttributeKey.BITRATE: 900, slsk.AttributeKey.DURATION: 210}


class FakeResult:
    username = "peer1"
    shared_items = [FakeFile()]


out = slsk.candidates_from_results([FakeResult()])
json.dumps(out)  # raised TypeError on aioslsk SearchResult before the fix
assert out == [{
    "username": "peer1",
    "filename": "Artist - Song.flac",
    "size": 30_000_000,
    "bitrate": 900,
    "duration": 210,
    "format": "flac",
    "index": 0,
}], out
print("soulseek_dl_test: ok")
