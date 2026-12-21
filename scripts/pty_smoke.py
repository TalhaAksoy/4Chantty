#!/usr/bin/env python3
"""End-to-end PTY smoke test for chantty --demo.

Drives the real binary through a pseudo-terminal (no external Python packages)
and checks rendered output for the main flows:

  pass 1 (xterm-like env, half blocks):
    board picker, NSFW toggle, board search, catalog, thread view, spoilers,
    bookmark, refresh + NEW posts, half-block image overlay, quotelink/backlink
    picker + jumps, in-thread search with counter, OSC 52 yank, palette theme
    switch, settings, filters overlay (add filter, collapse replies, clear),
    help overlay, clean quit and persisted config/library files.
  pass 2 (TERM_PROGRAM=ghostty, Kitty protocol):
    Kitty Unicode placeholder transmit (a=T,U=1,i=..,U+10EEEE cells) and the
    a=d,d=i,i=<id> delete command emitted when the image overlay closes.

Usage:
    CGO_ENABLED=0 go build -o /tmp/chantty ./cmd/chantty
    python3 scripts/pty_smoke.py /tmp/chantty --demo
"""
import base64
import fcntl
import os
import pty
import re
import select
import shutil
import signal
import struct
import sys
import termios
import time

BIN = sys.argv[1]
MODE_ARGS = sys.argv[2:] or ["--demo"]
BASE_HOME = "/tmp/chantty-pty-smoke"
RESULTS = []


def check(name, cond, detail=""):
    ok = bool(cond)
    RESULTS.append((name, ok))
    print(("PASS " if ok else "FAIL ") + name + ("" if ok else " :: " + str(detail)[:240]))
    return ok


ANSI_RE = re.compile(rb"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[P_^X].*?\x1b\\", re.S)


def strip_terminal(raw):
    raw = ANSI_RE.sub(b"", raw)
    return raw.decode("utf-8", "replace")


class Session:
    def __init__(self, home, env_extra=None, args=None, rows=36, cols=120):
        self.home = home
        master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        env = {
            "TERM": "xterm-256color",
            "HOME": home,
            "COLORTERM": "truecolor",
            "LANG": "en_US.UTF-8",
            "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        }
        if env_extra:
            env.update(env_extra)
        argv = [BIN, "--config", os.path.join(home, "config", "config.toml")] + (args or MODE_ARGS)
        pid = os.fork()
        if pid == 0:
            os.setsid()
            fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
            os.dup2(slave, 0)
            os.dup2(slave, 1)
            os.dup2(slave, 2)
            os.close(master)
            os.close(slave)
            os.execve(argv[0], argv, env)
        os.close(slave)
        self.pid = pid
        self.master = master
        self.buf = b""
        self.bg_answered = 0
        self.cpr_answered = 0
        self.status = None

    def raw_since(self, mark=0):
        return self.buf[mark:]

    def text_since(self, mark=0):
        return strip_terminal(self.buf[mark:])

    def drain(self, wait=0.6):
        end = time.time() + wait
        while time.time() < end:
            r, _, _ = select.select([self.master], [], [], 0.05)
            if r:
                try:
                    data = os.read(self.master, 1 << 20)
                except OSError:
                    break
                if not data:
                    break
                self.buf += data
                # Answer terminal queries issued by lipgloss/termenv at startup:
                # OSC 11 (background color) and CSI 6n (cursor position report).
                n_bg = self.buf.count(b"\x1b]11;?")
                while self.bg_answered < n_bg:
                    self.bg_answered += 1
                    os.write(self.master, b"\x1b]11;rgb:0e0e/1111/1616\x1b\\")
                n_cpr = self.buf.count(b"\x1b[6n")
                while self.cpr_answered < n_cpr:
                    self.cpr_answered += 1
                    os.write(self.master, b"\x1b[1;1R")

    def send(self, keys, wait=0.6, per_key=0.04):
        for ch in keys:
            os.write(self.master, ch.encode())
            time.sleep(per_key)
        self.drain(wait)

    def send_raw(self, data, wait=0.6):
        os.write(self.master, data)
        self.drain(wait)

    def wait_exit(self, timeout=4.0):
        end = time.time() + timeout
        while time.time() < end:
            p, st = os.waitpid(self.pid, os.WNOHANG)
            if p == self.pid:
                self.status = st
                return os.waitstatus_to_exitcode(st)
            time.sleep(0.05)
        try:
            os.kill(self.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(self.pid, 0)
        except ChildProcessError:
            pass
        return None


def pass_one():
    home = os.path.join(BASE_HOME, "pass1")
    shutil.rmtree(home, ignore_errors=True)
    os.makedirs(home, exist_ok=True)
    s = Session(home)
    s.drain(1.2)
    t = s.text_since(0)
    check("startup shows board picker", "Technology" in t and "chantty" in t and "Boards" in t, t[:200])
    check("demo badge and offline footer", "[DEMO]" in t and "offline" in t)
    check("NSFW boards hidden by default", "/b/ — Random" not in t and "26 boards" in t)

    mark = len(s.buf)
    s.send("n", 0.7)
    t = s.text_since(mark)
    check("n shows NSFW boards and persists", "36 boards" in t and "NSFW boards shown" in t)
    mark = len(s.buf)
    s.send("n", 0.7)

    mark = len(s.buf)
    s.send("/", 0.4)
    s.send("tech", 0.6)
    s.send("\r", 0.6)
    t = s.text_since(mark)
    check("board search filters live", "tech" in t and ("match" in t or "Filter" in t), t[:160])

    mark = len(s.buf)
    s.send("\r", 1.0)
    t = s.text_since(mark)
    check("catalog opens with threads", "Which Linux distro should I install?" in t and "Technology Sticky" in t and "[PINNED]" in t)
    check("catalog shows counts", "R:7" in t and "I:1" in t)

    mark = len(s.buf)
    s.send("j", 0.3)
    s.send("\r", 1.0)
    t = s.text_since(mark)
    check("thread opens", "Which Linux distro should I install?" in t and "File: distro_choices.png" in t)
    check("greentext decoded, no raw HTML", ">before you ask: yes, I already backed up my files" in t and "<span" not in t and "&gt;" not in t and "&quot;" not in t)
    check("backlink indicator + spoilers masked", "Replies: 54100201" in t and "█" in t)
    check("thread footer hints", "enter links" in t and "i image" in t and "I thumbs" in t, t[-160:])
    check("inline thumbnail renders in thread view (half blocks)", "▀" in t and "File: distro_choices.png" in t, t[-300:])

    # I toggles inline thumbnails off (placeholders/boxes removed) and back on.
    mark = len(s.buf)
    s.send("I", 0.7)
    t = s.text_since(mark)
    check("I disables inline thumbnails", "Inline thumbnails: off" in t, t[-250:])
    mark = len(s.buf)
    s.send("I", 1.0)
    t = s.text_since(mark)
    check("I re-enables inline thumbnails and reloads thumbnail", "Inline thumbnails: on" in t and "▀" in t, t[-300:])

    # In-thread search: live jump to first match, footer counter, n/N.
    mark = len(s.buf)
    s.send("/", 0.4)
    s.send("ubuntu", 0.8)
    t = s.text_since(mark)
    check("in-thread search live counter 1/2", "ubuntu" in t and "1/2" in t, t[-300:])
    s.send("\r", 0.5)
    mark = len(s.buf)
    s.send("n", 0.7)
    t = s.text_since(mark)
    check("n jumps to next match (2/2)", "2/2" in t and "Match 2/2" in t, t[-300:])
    s.send("N", 0.6)
    s.send("\x1b", 0.6)  # clear committed search
    s.send("g", 0.4)     # back to the OP

    # Spoilers, bookmark, refresh with new posts.
    mark = len(s.buf)
    s.send("x", 0.7)
    t = s.text_since(mark)
    check("x reveals spoilers", "Spoilers revealed" in t and "consume your entire weekend" in t)
    mark = len(s.buf)
    s.send("x", 0.6)
    s.send("b", 0.7)
    t = s.text_since(mark)
    check("bookmark from thread", "Bookmarked" in t, t[-200:])
    mark = len(s.buf)
    s.send("r", 1.0)
    s.send("G", 0.6)  # scroll to the bottom so the appended [NEW] posts are painted
    t = s.text_since(mark)
    check("refresh appends unread posts", "Loaded 2 new posts" in t and "[NEW]" in t, t[-250:])
    s.send("g", 0.4)  # back to the OP for the image overlay

    # Half-block image overlay (xterm environment -> halfblocks fallback).
    mark = len(s.buf)
    s.send("i", 1.5)
    t = s.text_since(mark)
    check("image overlay renders half blocks", "distro_choices.png" in t and "▀" in t and "halfblocks" in t, t[:200])
    s.send("\x1b", 0.7)

    # Backlink picker on the OP via Enter, jump, and jump back.
    mark = len(s.buf)
    s.send("\r", 0.7)
    t = s.text_since(mark)
    check("Enter on OP opens [Reply] backlink picker", "Replies to No.54100002" in t and "[Reply]" in t and ">>54100201" in t, t[:300])
    mark = len(s.buf)
    s.send("1", 0.7)
    t = s.text_since(mark)
    check("jump to reply pushes history", "Jumped to No.54100201" in t, t[-200:])
    mark = len(s.buf)
    s.send("u", 0.7)
    t = s.text_since(mark)
    check("u jumps back to OP", "Jumped back to No.54100002" in t, t[-200:])

    # R opens replies-only selector; Esc closes.
    mark = len(s.buf)
    s.send("R", 0.7)
    t = s.text_since(mark)
    check("R opens replies picker", "Replies to No.54100002" in t and "[Reply]" in t)
    s.send("\x1b", 0.6)

    # Multi-quote selector with [Quote] labels.
    s.send("j", 0.25)
    s.send("j", 0.25)
    mark = len(s.buf)
    s.send("\r", 0.7)
    t = s.text_since(mark)
    check("multi-quote picker labels [Quote]", "Quoted posts in No.54100202" in t and "[Quote]" in t, t[:300])
    mark = len(s.buf)
    s.send("2", 0.7)
    t = s.text_since(mark)
    check("number key jumps to quoted post", "Jumped to No.54100002" in t)
    mark = len(s.buf)
    s.send("u", 0.7)
    t = s.text_since(mark)
    check("u jumps back to quoting post", "Jumped back to No.54100202" in t)

    # OSC 52 yank of the selected post URL.
    mark = len(s.buf)
    s.send("y", 0.7)
    raw = s.raw_since(mark)
    t = s.text_since(mark)
    want_url = "https://boards.4chan.org/g/thread/54100002#p54100202"
    m = re.search(rb"\x1b\]52;c;([A-Za-z0-9+/=]+)\x07", raw)
    decoded = base64.b64decode(m.group(1)).decode() if m else ""
    check("y yanks post URL via OSC 52 + footer confirmation", m is not None and decoded == want_url and "Copied URL" in t, f"url={decoded!r}")

    # Command palette: live theme switch.
    mark = len(s.buf)
    s.send(":", 0.4)
    s.send("mocha", 0.7)
    s.send("\r", 0.8)
    t = s.text_since(mark)
    check("palette switches theme live", "Theme: mocha" in t, t[:200])

    # Settings overlay (Sprint 2 rows visible).
    mark = len(s.buf)
    s.send("S", 0.7)
    t = s.text_since(mark)
    check("settings overlay lists Sprint 2 options", "Settings" in t and "Image protocol" in t and "Prefer thumbnails" in t and "Hide filtered replies" in t and "Manage filters" in t, t[:400])
    s.send("\x1b", 0.6)

    # Filters overlay: add a word filter, turn on reply collapsing, close it.
    mark = len(s.buf)
    s.send(":", 0.4)
    s.send("manage filters", 0.8)
    s.send("\r", 0.7)
    t = s.text_since(mark)
    check("palette opens Filters overlay", "Filters" in t and "Word filters (0)" in t and "Add word filter" in t, t[:400])
    mark = len(s.buf)
    s.send("\r", 0.6)  # first row is "+ Add word filter…"
    s.send("ubuntu", 0.7)
    s.send("\r", 0.7)
    t = s.text_since(mark)
    check("filter added from overlay returns to Filters", "Filters · 1 active" in t and '"ubuntu"' in t and "Word filters (1)" in t, t[:400])
    # Rows now: [0] word ubuntu, [1] Add word, [2] Add subject, [3] toggle, [4] clear.
    mark = len(s.buf)
    s.send("jjj", 0.3)
    s.send("\r", 0.7)
    t = s.text_since(mark)
    check("filters overlay toggles reply collapsing", "Hide matching replies in threads: on" in t, t[:300])
    mark = len(s.buf)
    s.send("\x1b", 0.8)
    t = s.text_since(mark)
    check("closing Filters shows collapsed matching replies", "hidden by local filter" in t and '"ubuntu"' in t, t[-400:])

    # Clear filters again via the overlay (last row after "G").
    mark = len(s.buf)
    s.send(":", 0.4)
    s.send("manage filters", 0.8)
    s.send("\r", 0.7)
    s.send("G", 0.4)
    s.send("\r", 0.8)
    t = s.text_since(mark)
    # (The title "Filters · 0 active" was unchanged before/after, so the diff
    # renderer only paints the status and the changed list line.)
    check("filters overlay clears all filters", "Cleared all local" in t and "Word filters (0)" in t and "(none)" in t, t[:400])
    s.send("\x1b", 0.7)

    # Help overlay and back out.
    mark = len(s.buf)
    s.send("?", 0.7)
    t = s.text_since(mark)
    check("help overlay opens", "Help · keybindings" in t and "Global" in t and "Board picker" in t, t[:300])
    s.send("\x1b", 0.6)
    mark = len(s.buf)
    s.send("\x1b", 0.7)
    t = s.text_since(mark)
    check("esc returns to catalog", "Which Linux distro should I install?" in t and "Sort:" in t, t[:250])
    s.send("\x1b", 0.7)  # back to board picker

    # Clean quit.
    os.write(s.master, b"q")
    s.drain(0.8)
    code = s.wait_exit()
    check("clean quit exits with code 0", code == 0, f"exit code {code}")

    # Persisted files.
    cfg_path = os.path.join(home, "config", "config.toml")
    lib_path = os.path.join(home, "config", "library.toml")
    check("config.toml written", os.path.exists(cfg_path))
    check("library.toml written", os.path.exists(lib_path))
    if os.path.exists(cfg_path):
        cfg = open(cfg_path).read()
        check("config persisted theme and filter_replies", 'theme = "mocha"' in cfg and "filter_replies = true" in cfg, cfg)
        check("config persisted [media] prefer_thumbnail = true", "[media]" in cfg and "prefer_thumbnail = true" in cfg, cfg)
        check("config persisted inline_thumbnails = true and inline_thumb_rows = 6", "inline_thumbnails = true" in cfg and "inline_thumb_rows = 6" in cfg, cfg)
        check("config kept spoilers masked after second x", "reveal_spoilers = false" in cfg, cfg)
    if os.path.exists(lib_path):
        lib = open(lib_path).read()
        check("library persisted bookmark and read state", "thread_no = 54100002" in lib and '"g/54100002"' in lib, lib)


def pass_two_kitty():
    home = os.path.join(BASE_HOME, "pass2-kitty")
    shutil.rmtree(home, ignore_errors=True)
    os.makedirs(home, exist_ok=True)
    env = {"TERM": "xterm-ghostty", "TERM_PROGRAM": "ghostty"}
    s = Session(home, env_extra=env, args=["--demo", "--board", "g"])
    s.drain(1.5)
    t = s.text_since(0)
    check("kitty pass: --board g opens catalog directly", "/g/" in t and "Catalog" in t and "Which Linux distro should I install?" in t, t[:300])
    mark = len(s.buf)
    s.send("j", 0.3)
    s.send("\r", 1.4)
    t = s.text_since(mark)
    open_raw = s.raw_since(mark)
    check("kitty pass: thread opens", "Which Linux distro should I install?" in t and "File: distro_choices.png" in t)
    inline_ids = [int(x) for x in re.findall(rb"\x1b_Ga=T[^\x1b]*U=1,i=(\d+)", open_raw)]
    check("kitty pass: inline thumbnail auto-transmits with U=1 + dedicated id",
          len(inline_ids) == 1 and 0x200000 <= inline_ids[0] <= 0x3FFFFF, f"ids={inline_ids}")
    check("kitty pass: inline placeholder cells render in thread view", "\U0010EEEE" in t and "i image" in t and "I thumbs" in t, t[:200])
    inline_id = inline_ids[0] if inline_ids else 0

    mark = len(s.buf)
    s.send("i", 1.5)
    raw = s.raw_since(mark)
    t = s.text_since(mark)
    overlay_ids = [int(x) for x in re.findall(rb"\x1b_Ga=T[^\x1b]*U=1,i=(\d+)", raw)]
    overlay_id = overlay_ids[0] if overlay_ids else 0
    check("kitty pass: full overlay transmit uses a separate id range", len(overlay_ids) == 1 and overlay_id >= 0x600000 and overlay_id != inline_id, f"overlay={overlay_ids} inline={inline_ids}")
    check("kitty pass: overlay placeholder grid uses U+10EEEE cells", "\U0010EEEE" in t and "kitty · Unicode placeholders" in t and b"q=2" in raw, t[:200])

    mark = len(s.buf)
    s.send("\x1b", 0.8)  # close full overlay only
    raw = s.raw_since(mark)
    t = s.text_since(mark)
    check("kitty pass: closing overlay deletes only the overlay id", f"\x1b_Ga=d,d=i,i={overlay_id}\x1b\\".encode() in raw and f"a=d,d=i,i={inline_id}\x1b".encode() not in raw, raw[:200])
    check("kitty pass: inline thumbnail remains after closing overlay", "\U0010EEEE" in t and "Which Linux distro should I install?" in t, t[:200])

    mark = len(s.buf)
    s.send("\x1b", 0.8)  # leave the thread
    raw = s.raw_since(mark)
    t = s.text_since(mark)
    check("kitty pass: leaving thread deletes inline placement", f"\x1b_Ga=d,d=i,i={inline_id}\x1b\\".encode() in raw, raw[:200])
    check("kitty pass: catalog restored without placeholder cells", "\U0010EEEE" not in t and "Catalog" in t, t[:200])

    os.write(s.master, b"q")
    s.drain(0.6)
    code = s.wait_exit()
    check("kitty pass: clean quit exits with code 0", code == 0, f"exit code {code}")


def main():
    if "--demo" not in MODE_ARGS:
        print("pty_smoke.py only supports --demo mode")
        return 2
    pass_one()
    pass_two_kitty()
    failed = [name for name, ok in RESULTS if not ok]
    print(f"\n{len(RESULTS) - len(failed)}/{len(RESULTS)} checks passed")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
