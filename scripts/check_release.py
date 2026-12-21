#!/usr/bin/env python3
"""Run a release binary the way a new user would.

The binary is copied alone into an empty directory and started there with an
empty HOME, no Neovim on PATH and no VELOQL_* variables. It must start, unpack
its embedded Neovim into the user cache, edit a Query and send it to a local
endpoint. A second start must reuse the unpacked Neovim. This runs on this
machine; it is not a clean Mac.
"""
import argparse, codecs, fcntl, http.server, json, os, pathlib, pty, re, select, shutil, struct, subprocess, sys, tempfile, termios, threading, time, unicodedata

sys.dont_write_bytecode = True
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--binary', type=pathlib.Path, required=True)
args = parser.parse_args()


# A minimal terminal screen: enough of VT100 to read what the app draws.
class Screen:
    """Decode the renderer's cursor/erase operations for this ASCII fixture."""
    def __init__(self, width=100, height=20):
        self.width, self.height = width, height
        self.rows = [[' '] * width for _ in range(height)]
        self.x = self.y = 0
        self.saved = (0, 0)
        self.margin_top, self.margin_bottom = 0, height-1
        self.pending = ''
        self.decoder = codecs.getincrementaldecoder('utf-8')('replace')

    def feed(self, data):
        text = self.pending + self.decoder.decode(data)
        self.pending = ''
        i = 0
        while i < len(text):
            char = text[i]
            if char == '\x1b':
                if i + 1 == len(text):
                    self.pending = text[i:]
                    break
                if text[i + 1] == '[':
                    match = re.match(r'\x1b\[([0-?]*)([ -/]*)([@-~])', text[i:])
                    if not match:
                        self.pending = text[i:]
                        break
                    args, _, command = match.groups()
                    if command == 'm':
                        # This plane stores glyphs only. The performance oracle
                        # records SGR separately; colors never move this cursor.
                        i += len(match.group())
                        continue
                    params = [int(p or 0) for p in args.split(';')] if re.fullmatch(r'[0-9;]*', args) else []
                    n = (params[0] if params else 0) or 1
                    if command in ('H', 'f'):
                        self.y = (params[0] or 1) - 1 if params else 0
                        self.x = ((params[1] or 1) - 1) if len(params) > 1 else 0
                    elif command == 'A': self.y -= n
                    elif command == 'B': self.y += n
                    elif command == 'C': self.x += n
                    elif command == 'D': self.x -= n
                    elif command == 'G': self.x = n - 1
                    elif command == 'Z':
                        for _ in range(n): self.x = max(0, ((self.x-1)//8)*8)
                    elif command == 'I':
                        for _ in range(n): self.x = min(self.width-1, ((self.x//8)+1)*8)
                    elif command == 'd': self.y = n - 1
                    elif command == 'r':
                        self.margin_top = (params[0] or 1)-1 if params else 0
                        self.margin_bottom = (params[1] or self.height)-1 if len(params)>1 else self.height-1
                        self.x = self.y = 0
                    elif command in ('S','T'):
                        for _ in range(min(n,self.margin_bottom-self.margin_top+1)):
                            if command == 'S':
                                self.rows.pop(self.margin_top);self.rows.insert(self.margin_bottom,[' ']*self.width)
                            else:
                                self.rows.pop(self.margin_bottom);self.rows.insert(self.margin_top,[' ']*self.width)
                    elif command in ('L','M') and self.margin_top<=self.y<=self.margin_bottom:
                        for _ in range(min(n,self.margin_bottom-self.y+1)):
                            if command == 'L':
                                self.rows.pop(self.margin_bottom);self.rows.insert(self.y,[' ']*self.width)
                            else:
                                self.rows.pop(self.y);self.rows.insert(self.margin_bottom,[' ']*self.width)
                    elif command == 'J' and params and params[0] in (2, 3):
                        self.rows = [[' '] * self.width for _ in range(self.height)]
                    elif command == 'K':
                        mode = params[0] if params else 0
                        left, right = (0, self.width) if mode == 2 else (0, self.x+1) if mode == 1 else (self.x, self.width)
                        self.rows[self.y][left:right] = [' '] * (right-left)
                    elif command == 'X':
                        right = min(self.width, self.x+n)
                        self.rows[self.y][self.x:right] = [' '] * (right-self.x)
                    elif command in ('@', 'P'): # Insert/delete characters within this row.
                        count = min(n, self.width-self.x)
                        row = self.rows[self.y]
                        if command == '@':
                            row[self.x:] = [' '] * count + row[self.x:self.width-count]
                        else:
                            row[self.x:] = row[self.x+count:] + [' '] * count
                    self.x = max(0, min(self.width-1, self.x))
                    self.y = max(0, min(self.height-1, self.y))
                    i += len(match.group())
                    continue
                if text[i + 1] in ']P_':
                    match = re.search(r'\x07|\x1b\\', text[i + 2:])
                    if not match:
                        self.pending = text[i:]
                        break
                    i += 2 + match.end()
                    continue
                if text[i + 1] == '7': self.saved = self.x, self.y
                elif text[i + 1] == '8': self.x, self.y = self.saved
                elif text[i + 1] == 'M': # DEC reverse index (scroll down at top margin).
                    if self.y == self.margin_top:
                        self.rows.pop(self.margin_bottom);self.rows.insert(self.margin_top,[' ']*self.width)
                    else: self.y = max(0,self.y-1)
                elif text[i + 1] in ('D','E'): # Index / next line.
                    if text[i + 1] == 'E': self.x = 0
                    if self.y == self.margin_bottom:
                        self.rows.pop(self.margin_top);self.rows.insert(self.margin_bottom,[' ']*self.width)
                    else: self.y = min(self.height-1,self.y+1)
                i += 2
                continue
            if char == '\r': self.x = 0
            elif char == '\t': self.x = min(self.width-1,((self.x//8)+1)*8)
            elif char == '\n':
                if self.y == self.margin_bottom:
                    self.rows.pop(self.margin_top);self.rows.insert(self.margin_bottom,[' ']*self.width)
                else: self.y = min(self.height-1, self.y+1)
            elif char == '\b': self.x = max(0, self.x-1)
            elif char >= ' ':
                self.rows[self.y][self.x] = char
                width = 2 if unicodedata.east_asian_width(char) in ('W', 'F') else 1
                if width == 2 and self.x+1 < self.width:
                    self.rows[self.y][self.x+1] = ''
                self.x = min(self.width-1, self.x+width)
            i += 1

    def strip(self):
        return ''.join(self.rows[0][28:91]).replace('⋯', ' ')

received = []
class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        payload = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        if payload.get('operationName') in ('VeloqlCapabilities', 'IntrospectionQuery'):
            body = b'{"errors":[{"message":"no schema here"}]}'
        else:
            received.append(payload)
            body = b'{"data":{"releaseResponse":true}}'
        self.send_response(200); self.send_header('Content-Type', 'application/json'); self.end_headers(); self.wfile.write(body)
    def log_message(self, *a): pass

server = http.server.HTTPServer(('127.0.0.1', 0), Handler)
threading.Thread(target=server.serve_forever, daemon=True).start()

def run(app, home, state, steps):
    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 42, 140, 0, 0))
    env = {'HOME': str(home), 'PATH': '/usr/bin:/bin', 'TERM': 'xterm-256color', 'COLORTERM': 'truecolor', 'LANG': 'en_US.UTF-8'}
    start = time.monotonic()
    process = subprocess.Popen([str(app / 'veloql'), '--state', str(state)], cwd=app, stdin=slave, stdout=slave, stderr=slave, env=env, start_new_session=True)
    os.close(slave)
    screen = Screen(140, 42)
    def view(): return '\n'.join(''.join(row) for row in screen.rows)
    def wait(predicate, label):
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            if select.select([master], [], [], .05)[0]:
                try: data = os.read(master, 65536)
                except OSError: break
                screen.feed(data)
            if predicate():
                print(f'PASS {label} ({time.monotonic() - start:.2f} s after start)', flush=True); return
        raise AssertionError(label + '\n' + view())
    def send(data, after=0):
        # after: seconds to keep reading the screen. An app blocked on unread
        # output stops reading input, and keys then arrive together (an Esc
        # and the next key read as Alt+key).
        os.write(master, data)
        deadline = time.monotonic() + after
        while time.monotonic() < deadline:
            if select.select([master], [], [], .02)[0]:
                try: screen.feed(os.read(master, 65536))
                except OSError: return
    def paste(text): send(b'\x1b[200~' + text.encode() + b'\x1b[201~')
    try:
        steps(wait, send, paste, view)
    finally:
        # Esc closes any overlay; Ctrl+Q then quits from any pane, editors
        # included in default mode. Each Esc waits out the reader's escape
        # timeout so it is not read as Alt+key.
        for _ in range(2):
            send(b'\x1b', .15)
        send(b'\x11')
        try: process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill(); process.wait()
        os.close(master)

with tempfile.TemporaryDirectory(prefix='veloql-release-') as root:
    root = pathlib.Path(root)
    app, home = root / 'app', root / 'home'
    app.mkdir(); home.mkdir()
    shutil.copy2(args.binary, app / 'veloql')
    state = home / 'session.json'
    url = f'http://127.0.0.1:{server.server_port}/graphql'
    state.write_text(json.dumps({'workspaces': [{'name': 'Release', 'tabs': [{'name': 'Request', 'request': {'url': url}}]}]}))

    def first(wait, send, paste, view):
        wait(lambda: 'Variables' in view() and 'No response yet' in view(), 'starts from an empty directory with an empty HOME')
        send(b'4', .15)  # pane 4 (Query) takes typing once focused
        paste('query ReleaseCheck { __typename }')
        wait(lambda: 'ReleaseCheck' in view(), 'edits a Query in the embedded Neovim')
        send(b'\x1b[15~')
        wait(lambda: 'releaseResponse' in view() and received, 'sends the request and shows the response')
    run(app, home, state, first)
    assert received[-1].get('query') == 'query ReleaseCheck { __typename }', received
    caches = sorted((home / 'Library/Caches/veloql').glob('nvim-*/bin/nvim')) if sys.platform == 'darwin' else sorted((home / '.cache/veloql').glob('nvim-*/bin/nvim'))
    assert len(caches) == 1, caches
    unpacked = caches[0].parent.parent
    assert (unpacked / 'LICENSE.txt').read_text().startswith('Copyright Neovim contributors'), 'license notices unpacked'
    print('PASS Neovim unpacked once into', unpacked.relative_to(home), 'with its license', flush=True)
    assert sorted(p.name for p in app.iterdir()) == ['veloql'], list(app.iterdir())
    print('PASS nothing written beside the binary', flush=True)
    stamp = caches[0].stat().st_mtime_ns

    def second(wait, send, paste, view):
        wait(lambda: 'ReleaseCheck' in view(), 'second start reopens the saved Query')
    run(app, home, state, second)
    again = sorted(unpacked.parent.glob('nvim-*'))
    assert again == [unpacked] and caches[0].stat().st_mtime_ns == stamp, again
    print('PASS second start reuses the unpacked Neovim', flush=True)
server.shutdown()
