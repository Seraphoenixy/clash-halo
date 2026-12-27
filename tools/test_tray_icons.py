import struct
import tempfile
import unittest
from pathlib import Path

import tray_icon_gen


class Layer:
    def __init__(self, size):
        self.width = self.height = size

    def save(self, stream, format):
        assert format == "PNG"
        stream.write(str(self.width).encode())


class TrayIcons(unittest.TestCase):
    def test_generation_only_writes_data(self):
        with tempfile.TemporaryDirectory() as folder:
            target = Path(folder) / "trayicon_gen.go"
            tray_icon_gen.build(lambda size, *args, **kwargs: Layer(size), [], target)
            data = target.read_text(encoding="utf-8")
            self.assertNotIn("func ", data)
            self.assertNotIn("internal/state", data)
            for key in ("Idle", "Active", "Tun"):
                self.assertIn("trayIcon" + key + " = []byte", data)

    def test_icon_offsets_and_256px_size(self):
        data = tray_icon_gen.ico_bytes([Layer(256), Layer(16)])
        self.assertEqual(struct.unpack_from("<HHH", data), (0, 1, 2))
        self.assertEqual(struct.unpack_from("<BBBBHHII", data, 6), (16, 16, 0, 0, 1, 32, 2, 38))
        self.assertEqual(struct.unpack_from("<BBBBHHII", data, 22), (0, 0, 0, 0, 1, 32, 3, 40))
        self.assertEqual(data[38:], b"16256")


if __name__ == "__main__":
    unittest.main()
