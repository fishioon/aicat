#!/usr/bin/env python3
import argparse
import os
import secrets
import shutil
import sqlite3
from pathlib import Path


def migrate(home: Path, dry_run: bool) -> None:
    db_path = home / "rooms.db"
    if not db_path.exists():
        print(f"No rooms.db found at {db_path}")
        return

    conn = sqlite3.connect(str(db_path))
    conn.row_factory = sqlite3.Row
    version = conn.execute("PRAGMA user_version").fetchone()[0]
    cols = {r[1] for r in conn.execute("PRAGMA table_info(rooms)").fetchall()}
    if version >= 2 and "room_id" in cols:
        print("rooms.db is already on schema v2")
        conn.close()
        return

    rows = conn.execute("SELECT * FROM rooms").fetchall()
    mapping: dict[str, str] = {}
    new_rows = []
    for row in rows:
        old_id = row["id"]
        new_id = secrets.token_hex(16)
        mapping[old_id] = new_id
        new_rows.append((
            new_id,
            row["channel"],
            row["source"],
            row["conversation"],
            row["registered"],
            row["kind"],
            row["peer_id"],
            row["name"],
            row["avatar"],
            row["last_message"],
            row["last_message_type"] if "last_message_type" in cols else "",
            row["message_bytes"],
            row["created_at"],
            row["updated_at_ms"],
            row["members_json"],
            row["settings_json"],
            row["runtime_json"],
        ))

    print(f"Found {len(rows)} room(s) to migrate:")
    for old_id, new_id in mapping.items():
        print(f"  {old_id} -> {new_id}")

    if dry_run:
        conn.close()
        return

    backup = db_path.with_suffix(".db.v1.bak")
    shutil.copy2(db_path, backup)
    print(f"Backup saved to {backup}")

    with conn:
        conn.execute("ALTER TABLE rooms RENAME TO rooms_v1")
        conn.executescript("""
            DROP INDEX IF EXISTS idx_rooms_direct_peer;
            DROP INDEX IF EXISTS idx_rooms_list;
            CREATE TABLE rooms (
                id                INTEGER PRIMARY KEY AUTOINCREMENT,
                room_id           TEXT NOT NULL UNIQUE,
                channel           TEXT NOT NULL,
                source            TEXT NOT NULL,
                conversation      TEXT NOT NULL,
                registered        INTEGER NOT NULL DEFAULT 0,
                kind              TEXT NOT NULL DEFAULT '',
                peer_id           TEXT NOT NULL DEFAULT '',
                name              TEXT NOT NULL DEFAULT '',
                avatar            TEXT NOT NULL DEFAULT '',
                last_message      TEXT NOT NULL DEFAULT '',
                last_message_type TEXT NOT NULL DEFAULT '',
                message_bytes     INTEGER NOT NULL DEFAULT 0,
                created_at        TEXT NOT NULL DEFAULT '',
                updated_at_ms     INTEGER NOT NULL DEFAULT 0,
                members_json      TEXT NOT NULL DEFAULT '{}',
                settings_json     TEXT NOT NULL DEFAULT '',
                runtime_json      TEXT NOT NULL DEFAULT '',
                UNIQUE(source, conversation)
            );
            CREATE INDEX idx_rooms_direct_peer
                ON rooms(channel, source, registered, kind, peer_id)
                WHERE registered = 1 AND kind = 'direct' AND peer_id != '';
            CREATE INDEX idx_rooms_list
                ON rooms(registered, updated_at_ms DESC, room_id ASC);
            CREATE TABLE IF NOT EXISTS seen_messages (
                room_id TEXT NOT NULL,
                msgid   TEXT NOT NULL,
                PRIMARY KEY (room_id, msgid)
            );
        """)
        conn.executemany("""
            INSERT INTO rooms (
                room_id, channel, source, conversation, registered, kind, peer_id,
                name, avatar, last_message, last_message_type, message_bytes,
                created_at, updated_at_ms, members_json, settings_json, runtime_json
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        """, new_rows)
        conn.execute("DROP TABLE rooms_v1")
        conn.execute("PRAGMA user_version = 2")
    conn.close()

    rooms_dir = home / "rooms"
    for old_id, new_id in mapping.items():
        src = rooms_dir / old_id
        dst = rooms_dir / new_id
        if src.exists() and not dst.exists():
            os.rename(src, dst)

    for cfg_name in ("aicat.yaml", "config.yaml"):
        cfg_path = home / cfg_name
        if not cfg_path.exists():
            continue
        original = cfg_path.read_text(encoding="utf-8")
        updated = original
        for old_id, new_id in mapping.items():
            updated = updated.replace(old_id, new_id)
        if updated != original:
            shutil.copy2(cfg_path, cfg_path.with_suffix(".yaml.v1.bak"))
            cfg_path.write_text(updated, encoding="utf-8")
            print(f"Updated room IDs in {cfg_name}")

    print("Migration completed.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Migrate AICat rooms.db from schema v1 (64-hex hash) to v2 (autoincrement id + 32-hex room_id)")
    parser.add_argument("--home", required=True, help="Path to AICat home directory")
    parser.add_argument("--dry-run", action="store_true", help="Preview changes without modifying files")
    args = parser.parse_args()
    migrate(Path(args.home).expanduser(), args.dry_run)
