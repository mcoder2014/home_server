#!/usr/bin/env python3
"""停服核对 blog_posts 的完整引用与博客私有目录；默认只预览。"""

import argparse
import hashlib
import json
import os
import re
import sqlite3
import stat
import subprocess
import sys
import tempfile
from contextlib import closing, contextmanager
from pathlib import Path


# 一条主库连接、一个只读快照。HEX 使正文内的换行、制表符均不能影响流式行边界。
SNAPSHOT_SQL = b"""
SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
START TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY;
SELECT CONCAT_WS(' ', 'BEGIN', HEX(DATABASE()), HEX(@@hostname), @@port, @@server_id,
                 @@global.read_only, COUNT(*), IFNULL(MAX(id),0)) FROM blog_posts;
SELECT CONCAT_WS(' ', 'ROW', id, owner_user_id, HEX(body_json)) FROM blog_posts ORDER BY id;
SELECT 'END';
COMMIT;
"""
ID = re.compile(r"[1-9][0-9]{0,18}")
NAME = re.compile(r"[0-9a-f]{32}")
STAGED = re.compile(r"upload-[0-9]+")
MAX_ROW = 34 << 20  # HEX(MEDIUMTEXT) 加行头。
DIR_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW


@contextmanager
def open_directory(parent, name):
    fd = os.open(name, DIR_FLAGS, dir_fd=parent)
    try:
        yield fd
    finally:
        os.close(fd)


@contextmanager
def storage_directory(root):
    if not root.is_absolute() or root == Path("/") or ".." in root.parts:
        raise ValueError("请指定博客专用目录的绝对路径")
    fd = os.open("/", DIR_FLAGS)
    try:
        for part in root.parts[1:]:
            child = os.open(part, DIR_FLAGS, dir_fd=fd)
            os.close(fd)
            fd = child
        yield fd
    finally:
        os.close(fd)


def decimal_id(value):
    if not isinstance(value, str) or not ID.fullmatch(value) or int(value) >= 1 << 63:
        raise ValueError("遇到了无效的账号、文章或图片 ID")
    return value


def load_references(lines, db, database):
    header = lines.readline(4096).decode("ascii").rstrip("\n").split(" ")
    if (len(header) != 8 or header[0] != "BEGIN" or bytes.fromhex(header[1]).decode() != database
            or not header[2] or header[5] != "0"):
        raise ValueError("缺少主库一致性快照标记，或连接的库名与预期不同")
    expected, maximum = int(header[6]), int(header[7])
    count = last = 0
    while True:
        record = lines.readline(MAX_ROW + 1)
        if not record or len(record) > MAX_ROW or not record.endswith(b"\n"):
            raise ValueError("引用扫描中断或单行超过 MEDIUMTEXT 限制")
        if record == b"END\n":
            break
        tag, post_id, owner, encoded = record.rstrip(b"\n").decode("ascii").split(" ", 3)
        current = int(decimal_id(post_id))
        if tag != "ROW" or current <= last:
            raise ValueError("主帖扫描包含重复或乱序记录")
        decimal_id(owner)
        body = json.loads(bytes.fromhex(encoded))
        if not isinstance(body, list) or not body:
            raise ValueError(f"文章 {current} 的正文结构无法核对")
        for block in body:
            if not isinstance(block, dict):
                raise ValueError(f"文章 {current} 的内容块无法识别")
            typ = block.get("type")
            if typ in ("paragraph", "quote") and not (block.keys() - {"type", "text"}):
                continue
            if typ != "image" or block.keys() - {"type", "label", "image_id", "storage_key", "content_type", "digest"}:
                raise ValueError(f"文章 {current} 含未知内容块或媒体字段")
            image_id = decimal_id(block.get("image_id"))
            key = block.get("storage_key")
            parts = key.split("/") if isinstance(key, str) else []
            if len(parts) != 3 or parts[:2] != [owner, image_id] or not NAME.fullmatch(parts[2]):
                raise ValueError(f"文章 {current} 的图片键与所有者或图片 ID 不符")
            db.execute("INSERT OR IGNORE INTO live(path) VALUES (?)", (key,))
        count += 1
        last = current
    if lines.readline(1) or count != expected or last != maximum:
        raise ValueError("读取的文章总数、最大 ID 或结束位置与快照不一致")
    return header


def query_primary(db, defaults_file, database):
    cfg = defaults_file.lstat()
    if (not stat.S_ISREG(cfg.st_mode) or cfg.st_mode & 0o077 or cfg.st_uid not in (0, os.geteuid())):
        raise ValueError("MySQL defaults 文件必须由当前用户或 root 所有，仅属主可读写")
    command = ["mysql", "--defaults-file=" + str(defaults_file.absolute()), "--database=" + database,
               "--default-character-set=utf8mb4", "--quick", "--batch", "--raw", "--skip-column-names", "--skip-reconnect"]
    with tempfile.TemporaryFile() as query, tempfile.TemporaryFile() as stderr:
        query.write(SNAPSHOT_SQL)
        query.seek(0)
        with subprocess.Popen(command, stdin=query, stdout=subprocess.PIPE, stderr=stderr) as proc:
            parse_error = None
            try:
                header = load_references(proc.stdout, db, database)
            except ValueError as error:
                parse_error = error
            finally:
                proc.stdout.close()
            status = proc.wait()
            if status:
                # A MySQL error may contain hostnames, account names or source data.
                stderr.seek(0)
                code = re.search(rb"(?m)^ERROR ([0-9]{3,5})\b", stderr.read(4096))
                if code or status > 0 or parse_error is None:
                    detail = "，MySQL " + code[1].decode("ascii") if code else ""
                    raise ValueError(f"mysql 未能完成只读快照（退出码 {status}{detail}），请检查连接、库名及 SELECT 权限")
            if parse_error is not None:
                raise parse_error
            return header


def fingerprint(info):
    return (info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns)


def inventory(root_fd, db):
    """文件系统扫描完整后才允许删除。目录 fd 与 O_NOFOLLOW 保证扫描不会经过链接。"""
    device = os.fstat(root_fd).st_dev
    staging_seen = False
    def walk(fd, parents):
        nonlocal staging_seen
        with os.scandir(fd) as entries:
            for entry in entries:
                name = entry.name
                info = entry.stat(follow_symlinks=False)
                if info.st_dev != device or stat.S_ISLNK(info.st_mode):
                    raise ValueError("媒体目录中出现符号链接或跨设备目录")
                staging = parents == (".staging",)
                if (not parents or len(parents) == 1) and not staging:
                    if not parents and name == ".staging":
                        staging_seen = True
                    else:
                        decimal_id(name)
                    if not stat.S_ISDIR(info.st_mode):
                        raise ValueError("媒体目录出现非目录的账号或图片 ID")
                    with open_directory(fd, name) as sub:
                        walk(sub, (*parents, name))
                    continue
                if not ((STAGED if staging else NAME).fullmatch(name) and stat.S_ISREG(info.st_mode) and info.st_nlink == 1):
                    raise ValueError("媒体目录中出现未知文件、硬链接或特殊文件")
                path = "/".join((*parents, name))
                if not staging and db.execute("UPDATE live SET present=1 WHERE path=?", (path,)).rowcount:
                    continue
                db.execute("INSERT INTO candidates VALUES (?,?,?,?,?,?)", (path, *fingerprint(info)))
    walk(root_fd, ())
    if not staging_seen:
        raise ValueError("目录缺少博客存储的 .staging")
    missing = db.execute("SELECT path FROM live WHERE present=0 LIMIT 1").fetchone()
    if missing:
        raise ValueError("主库引用的图片在该目录缺失，停止清理：" + missing[0])


def review(db, root, root_fd, snapshot):
    live = db.execute("SELECT COUNT(*) FROM live").fetchone()[0]
    files, size = db.execute("SELECT COUNT(*), COALESCE(SUM(size),0) FROM candidates").fetchone()
    durable = db.execute("SELECT COUNT(*) FROM candidates WHERE path NOT LIKE '.staging/%'").fetchone()[0]
    digest = hashlib.sha256()
    # 摘要绑定数据库、目录 inode、全部 live 键和候选 inode/时间，不能跨库复用预览。
    digest.update(json.dumps([snapshot, str(root), *fingerprint(os.fstat(root_fd))[:2]]).encode())
    for row in db.execute("SELECT path FROM live ORDER BY path"):
        digest.update(b"\nL" + row[0].encode())
    for row in db.execute("SELECT path,dev,ino,size,mtime,ctime FROM candidates ORDER BY path"):
        digest.update(b"\nC" + json.dumps(row).encode())
    return {"posts": int(snapshot[6]), "live_images": live, "candidate_files": files,
            "candidate_bytes": size, "staged_files": files-durable, "unverified_root": bool(durable and not live),
            "preview_sha256": digest.hexdigest()}


def unlink_candidates(root_fd, db):
    """只删除刚核对过的文件，逐级重新打开目录并在 unlink 前检查 inode 和文件状态。"""
    removed = 0
    for path, *expected in db.execute("SELECT path,dev,ino,size,mtime,ctime FROM candidates ORDER BY path"):
        parts = path.split("/")
        def unlink(directory, name):
            info = os.stat(name, dir_fd=directory, follow_symlinks=False)
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or fingerprint(info) != tuple(expected):
                raise ValueError("候选文件在预览后发生变化，停止清理：" + path)
            os.unlink(name, dir_fd=directory)
        with open_directory(root_fd, parts[0]) as owner:
            if parts[0] == ".staging":
                unlink(owner, parts[1])
            else:
                with open_directory(owner, parts[1]) as image:
                    unlink(image, parts[2])
        removed += 1
    return removed


def prepare(db):
    db.executescript("""CREATE TABLE live(path TEXT PRIMARY KEY, present INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID;
                        CREATE TABLE candidates(path TEXT PRIMARY KEY, dev INTEGER, ino INTEGER,
                                                size INTEGER, mtime INTEGER, ctime INTEGER) WITHOUT ROWID;""")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--storage-root", required=True, type=Path, help="与主库属于同一部署的 blogs.storage_root")
    parser.add_argument("--defaults-file", required=True, type=Path, help="mysql 客户端只读账号的私有配置")
    parser.add_argument("--database", required=True, help="当前运行配置使用的主数据库名")
    parser.add_argument("--list", action="store_true", help="逐行列出候选文件的相对路径")
    parser.add_argument("--apply", metavar="PREVIEW_SHA256", help="使用上一次预览的摘要执行清理")
    parser.add_argument("--writers-stopped", action="store_true", help="确认所有实例、导入和数据库维护写入均已停止")
    args = parser.parse_args()
    if args.apply and (not args.writers_stopped or not re.fullmatch(r"[0-9a-f]{64}", args.apply)):
        parser.error("实际删除需要有效的 --apply 摘要和 --writers-stopped")
    with tempfile.TemporaryDirectory(prefix="blog-media-gc-") as tmp, storage_directory(args.storage_root) as root:
        with closing(sqlite3.connect(Path(tmp) / "inventory.sqlite")) as db:
            prepare(db)
            header = query_primary(db, args.defaults_file, args.database)
            inventory(root, db)
            report = review(db, args.storage_root, root, header)
            if args.list:
                for (key,) in db.execute("SELECT path FROM candidates ORDER BY path"):
                    print(key)
            if args.apply:
                if report["preview_sha256"] != args.apply or report["unverified_root"]:
                    raise ValueError("预览已变化，或无法用一张已引用的图片确认库与目录匹配")
                report["removed"] = unlink_candidates(root, db)
            print(json.dumps(report, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, sqlite3.Error) as error:
        sys.exit(f"博客配图维护失败，{error}")
