import io
import json
import os
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from script import blog_media_gc as gc


LIVE = "12/45/" + "a" * 32
ORPHAN = "12/46/" + "b" * 32
STAGING = ".staging/upload-12345"
IMAGE = {"type": "image", "image_id": "45", "storage_key": LIVE, "digest": "e" * 64, "content_type": "image/png"}


def snapshot(rows):
    count = len(rows)
    maximum = max((p for p, _, _ in rows), default=0)
    header = f"BEGIN 74657374 686f7374 3306 1 0 {count} {maximum}\n"
    body = "".join(f"ROW {p} {o} {json.dumps(blocks).encode().hex()}\n" for p, o, blocks in rows)
    return (header + body + "END\n").encode()


class BlogMediaGCTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name).resolve()
        self.root = self.path / "media"
        self.root.mkdir()
        for key in (LIVE, ORPHAN, STAGING):
            target = self.root / key
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(key.encode())
        # 同一张图可以在文章内出现两次；库中还包含没有配图的文章。
        self.good = snapshot([(10, 12, [IMAGE, IMAGE]), (15, 13, [{"type": "paragraph", "text": "带换行\n的文字"}])])
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        gc.prepare(self.db)

    def test_no_deletion_until_checked_and_only_unreferenced_files_removed(self):
        header = gc.load_references(io.BytesIO(self.good), self.db, "test")
        with gc.storage_directory(self.root) as fd:
            gc.inventory(fd, self.db)
            info = gc.review(self.db, self.root, fd, header)
            self.assertEqual((info["posts"], info["live_images"], info["candidate_files"], info["staged_files"]), (2, 1, 2, 1))
            self.assertFalse(info["unverified_root"])
            self.assertEqual((self.root / LIVE).read_bytes(), LIVE.encode())
            self.assertTrue((self.root / ORPHAN).is_file())
            self.assertEqual(gc.unlink_candidates(fd, self.db), 2)
        self.assertTrue((self.root / LIVE).is_file())
        self.assertFalse((self.root / ORPHAN).exists())
        self.assertFalse((self.root / STAGING).exists())

    def test_incomplete_or_unrecognized_snapshot_rejected(self):
        corrupt = [
            self.good.replace(b" 2 15\n", b" 3 15\n", 1),
            self.good.replace(b" 2 15\n", b" 2 20\n", 1),
            self.good.replace(b" 1 0 2 ", b" 1 1 2 ", 1),
            self.good.removesuffix(b"END\n"),
            self.good + b"ROW 40",
            snapshot([(2, 12, [IMAGE]), (2, 12, [IMAGE])]),
            snapshot([(2, 12, [{"type": "new-media"}])]),
            snapshot([(2, 12, [{"type": "image", "image_id": "45"}])]),
            snapshot([(2, 13, [IMAGE])]),
            snapshot([(2, 12, [{"type": "paragraph", "text": "x", "storage_key": LIVE}])]),
        ]
        for payload in corrupt:
            with self.subTest(header=payload[:50]), self.assertRaises(ValueError):
                gc.load_references(io.BytesIO(payload), self.db, "test")
        self.assertTrue((self.root / ORPHAN).exists())

    def test_symlink_unknown_file_missing_live_or_identity_change_refused(self):
        gc.load_references(io.BytesIO(self.good), self.db, "test")
        for name in ("link", "99"):
            with self.subTest(name=name), gc.storage_directory(self.root) as fd:
                link = self.root / name
                link.symlink_to(self.path)
                with self.assertRaises(ValueError):
                    gc.inventory(fd, self.db)
                link.unlink()
                self.db.execute("DELETE FROM candidates")
        with gc.storage_directory(self.root) as fd:
            hardlink = self.root / ".staging" / "upload-76"
            os.link(self.root / LIVE, hardlink)
            with self.assertRaisesRegex(ValueError, "硬链接"):
                gc.inventory(fd, self.db)
            self.assertEqual((self.root / LIVE).read_bytes(), LIVE.encode())
            hardlink.unlink()
            self.db.execute("DELETE FROM candidates")
            unknown = self.root / "12" / "45" / "unrelated.txt"
            unknown.write_text("keep")
            with self.assertRaises(ValueError):
                gc.inventory(fd, self.db)
            unknown.unlink()
            self.db.execute("DELETE FROM candidates")
            (self.root / LIVE).unlink()
            self.db.execute("UPDATE live SET present=0")
            with self.assertRaisesRegex(ValueError, "缺失"):
                gc.inventory(fd, self.db)
            self.db.execute("DELETE FROM candidates")
            (self.root / LIVE).write_text("live")
            gc.inventory(fd, self.db)
            (self.root / STAGING).unlink()
            (self.root / STAGING).symlink_to(self.root/LIVE)
            with self.assertRaisesRegex(ValueError, "发生变化"):
                gc.unlink_candidates(fd, self.db)
            self.assertTrue((self.root / ORPHAN).is_file())
        linkdir = self.path / "linked-root"
        linkdir.symlink_to(self.root, target_is_directory=True)
        with self.assertRaises(OSError), gc.storage_directory(linkdir):
            pass

    def test_cli_preview_and_apply_revalidate_sql_exit_status_inventory_and_digest(self):
        # 独立进程模拟 mysql 的标准输入、逐行输出及退出状态。只操作此用例创建的临时文件。
        binary = self.path / "mysql"
        binary.write_text('#!/bin/sh\ncat >/dev/null\ncat "$TEST_SNAPSHOT"\nexit "$TEST_MYSQL_STATUS"\n')
        binary.chmod(0o700)
        config = self.path / "client.cnf"
        config.write_text("[client]\nuser=fixture\n"); config.chmod(0o600)
        data = self.path / "rows"
        data.write_bytes(self.good)
        env = {**os.environ, "PATH": str(self.path) + os.pathsep + os.environ["PATH"],
               "TEST_SNAPSHOT":str(data), "TEST_MYSQL_STATUS":"0"}
        cmd = [sys.executable, gc.__file__, "--storage-root", str(self.root), "--database", "test", "--defaults-file", str(config)]

        def invoke(*args):
            return subprocess.run(cmd + list(args), env=env, capture_output=True, text=True)

        preview = invoke()
        self.assertEqual(preview.returncode, 0, preview.stderr)
        token = json.loads(preview.stdout)["preview_sha256"]
        self.assertNotEqual(invoke("--apply", token).returncode, 0)
        env["TEST_MYSQL_STATUS"] = "2"
        failed = invoke("--writers-stopped", "--apply", token)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("退出码 2", failed.stderr)
        binary.write_text('#!/bin/sh\necho "ERROR 1045 (28000): private-fixture-details" >&2\nexit 1\n')
        failed = invoke()
        self.assertIn("MySQL 1045", failed.stderr)
        self.assertNotIn("private-fixture-details", failed.stderr)
        binary.write_text('#!/bin/sh\ncat >/dev/null\ncat "$TEST_SNAPSHOT"\nexit "$TEST_MYSQL_STATUS"\n')
        env["TEST_MYSQL_STATUS"] = "0"
        data.write_bytes(self.good.removesuffix(b"END\n"))
        self.assertNotEqual(invoke("--writers-stopped", "--apply", token).returncode, 0)
        data.write_bytes(snapshot([]))
        empty = json.loads(invoke().stdout)
        self.assertTrue(empty["unverified_root"])
        self.assertNotEqual(invoke("--writers-stopped", "--apply", empty["preview_sha256"]).returncode, 0)
        self.assertTrue((self.root / LIVE).exists())
        data.write_bytes(self.good)
        (self.root / ORPHAN).write_text("modified")
        self.assertNotEqual(invoke("--writers-stopped", "--apply", token).returncode, 0)
        new_token = json.loads(invoke().stdout)["preview_sha256"]
        self.assertTrue((self.root / STAGING).exists())
        applied = invoke("--writers-stopped", "--apply", new_token)
        self.assertEqual(applied.returncode, 0, applied.stderr)
        self.assertEqual(json.loads(applied.stdout)["removed"], 2)
        self.assertEqual((self.root / LIVE).read_bytes(), LIVE.encode())
        self.assertEqual(json.loads(invoke().stdout)["candidate_files"], 0)


if __name__ == "__main__":
    unittest.main()
