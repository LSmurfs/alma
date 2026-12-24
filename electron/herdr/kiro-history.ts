import crypto from 'crypto';
import fs from 'fs';
import os from 'os';
import path from 'path';

/**
 * Kiro CLI's sessions as a chat (server-go/internal/herdrtranscript/kirohistory.go).
 *
 * Kiro CLI (`kiro-cli chat`) keeps each session in
 * `~/.kiro/sessions/<bucket>/sess_<uuid>/`, the bucket being the first 16
 * hex digits of the SHA-256 of the folder it runs in: `session.json` names
 * the folder, the model and the effort, `messages.jsonl` holds the
 * session's events, one `{id, timestamp, payload}` per line, only ever
 * appended to. The prompts, replies, reasoning and tool calls are read into
 * Claude Code's transcript lines, written to a copy the chat follows as it
 * follows Claude Code's file (as Grok Build's are, grok-history.ts). Kiro
 * tells herdr no session: a pane's is the one its agent server locks, the
 * one its command line resumes, or the one its folder was last written to.
 */

export interface KiroLine {
    key: string;
    line: Record<string, unknown>;
}

/** Kiro CLI's home: `$KIRO_HOME` when absolute, else `~/.kiro`. */
export function kiroHome(env: NodeJS.ProcessEnv = process.env, home = os.homedir()): string {
    const k = env.KIRO_HOME?.trim();
    return k && path.isAbsolute(k) ? k : path.join(home, '.kiro');
}

export function kiroSessionsDir(home = kiroHome()): string {
    return path.join(home, 'sessions');
}

export function kiroCopiesDir(): string {
    return path.join(os.tmpdir(), 'alma-kiro-history');
}

const SESSION_ID = /^sess_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function obj(v: unknown): Record<string, unknown> {
    return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}

function str(v: unknown): string {
    return typeof v === 'string' ? v : '';
}

/** The bucket of the sessions Kiro runs in `folder`: its computeWorkspaceHash, of the path normalized as its normalizePath does. */
export function kiroBucket(folder: string, win = process.platform === 'win32'): string {
    const p = folder.replace(/\\/g, '/');
    let n = path.posix.normalize(p);
    if (n.length > 1) n = n.replace(/\/+$/, '');
    if (win && /^[A-Za-z]:$/.test(n) && p.length > 2) n += '/';
    if (win) n = n.toLowerCase();
    return crypto.createHash('sha256').update(n).digest('hex').slice(0, 16);
}

function names(dir: string): string[] {
    try {
        return fs.readdirSync(dir);
    } catch {
        return [];
    }
}

/** The folder of a session, found among all of Kiro's; null when there is none. */
export function kiroSessionDir(id: string, sessions = kiroSessionsDir()): string | null {
    if (!SESSION_ID.test(id)) return null;
    for (const b of names(sessions)) {
        const dir = path.join(sessions, b, id);
        if (fs.existsSync(path.join(dir, 'session.json'))) return dir;
    }
    return null;
}

/** A session's own messages.jsonl, which its turn is read from (core-status.ts kiroTurn); null when Kiro has no such session. */
export function kiroMessagesFile(id: string, sessions = kiroSessionsDir()): string | null {
    const dir = kiroSessionDir(id, sessions);
    return dir ? path.join(dir, 'messages.jsonl') : null;
}

function infoOf(dir: string): Record<string, unknown> {
    try {
        return obj(JSON.parse(fs.readFileSync(path.join(dir, 'session.json'), 'utf8')));
    } catch {
        return {};
    }
}

/** When a session was last written (ms): its session.json or messages.jsonl, whichever is newer; -1 for neither. */
function writtenAt(dir: string): number {
    let w = -1;
    for (const f of ['session.json', 'messages.jsonl']) {
        try {
            w = Math.max(w, fs.statSync(path.join(dir, f)).mtimeMs);
        } catch {
            /* not there */
        }
    }
    return w;
}

/**
 * The session Kiro most recently wrote to in `cwd`, leaving out those last
 * written before `since` (ms) and a workflow's own sessions (they name the
 * one that started them).
 */
export function kiroSessionIn(cwd: string, since = 0, sessions = kiroSessionsDir(), win = process.platform === 'win32'): string | null {
    if (!cwd) return null;
    const buckets = new Set([kiroBucket(cwd, win)]);
    if (!win) {
        try {
            buckets.add(kiroBucket(fs.realpathSync(cwd), false));
        } catch {
            /* missing or remote path */
        }
    }
    const cands: { dir: string; id: string; at: number }[] = [];
    for (const b of buckets) {
        for (const id of names(path.join(sessions, b))) {
            if (!SESSION_ID.test(id)) continue;
            const dir = path.join(sessions, b, id);
            const at = writtenAt(dir);
            if (at >= 0 && at >= since) cands.push({ dir, id, at });
        }
    }
    cands.sort((a, b) => b.at - a.at);
    return cands.find(c => !infoOf(c.dir).rootConversationId)?.id ?? null;
}

/** The session a `kiro-cli chat` command line resumes (`--resume-id <id>`, `--resume-id=<id>`), null for none. */
export function kiroResumeId(argv: readonly string[] | null | undefined): string | null {
    const list = argv ?? [];
    for (let i = 0; i < list.length; i++) {
        const v = list[i].startsWith('--resume-id=') ? list[i].slice('--resume-id='.length) : list[i] === '--resume-id' ? list[i + 1] : undefined;
        if (v !== undefined) return SESSION_ID.test(v) ? v : null;
    }
    return null;
}

/** The session in `cwd` whose `.lock` (`{"pid":…}`, written by Kiro's agent server as it opens it) names a pid `mine` accepts. */
export function kiroSessionLockedBy(
    cwd: string,
    mine: (pid: number) => boolean,
    sessions = kiroSessionsDir(),
    win = process.platform === 'win32'
): string | null {
    if (!cwd) return null;
    const bucket = path.join(sessions, kiroBucket(cwd, win));
    for (const id of names(bucket)) {
        if (!SESSION_ID.test(id)) continue;
        try {
            const pid = obj(JSON.parse(fs.readFileSync(path.join(bucket, id, '.lock'), 'utf8'))).pid;
            if (typeof pid === 'number' && mine(pid)) return id;
        } catch {
            /* no lock */
        }
    }
    return null;
}

/** A Kiro CLI tool call under the name and input of Claude Code's matching tool, an MCP tool (Kiro's tool_call) as mcp__server__tool. */
export function kiroTool(name: string, a: Record<string, unknown>): { name: string; input: Record<string, unknown> } {
    switch (name) {
        case 'execute_bash':
            return {
                name: 'Bash',
                input: { command: a.command, description: a.description, timeout: a.timeout ?? undefined, run_in_background: a.run_in_background },
            };
        case 'read_file':
        case 'read_files':
            return { name: 'Read', input: { file_path: a.path, offset: a.offset ?? undefined, limit: a.limit ?? undefined } };
        case 'fs_write':
            return { name: 'Write', input: { file_path: a.path, content: a.text } };
        case 'str_replace':
            return { name: 'Edit', input: { file_path: a.path, old_string: a.oldStr ?? '', new_string: a.newStr ?? '', replace_all: a.replace_all } };
        case 'grep_search':
            return { name: 'Grep', input: { pattern: a.query, glob: a.includePattern ?? undefined } };
        case 'file_search':
            return { name: 'Glob', input: { pattern: a.query } };
        case 'list_directory':
            return { name: 'Bash', input: { command: `ls ${str(a.path)}`.trim() } };
        case 'web_fetch':
            return { name: 'WebFetch', input: { url: a.url } };
        case 'remote_web_search':
            return { name: 'WebSearch', input: { query: a.query } };
        case 'tool_call': {
            // Its tool_id is `tool::<server>::<tool>`, `<server>::<tool>`, or `tool::<a tool of Kiro's own>`.
            const args = obj(a.arguments);
            const parts = str(a.tool_id)
                .replace(/^tool::/, '')
                .split('::');
            if (parts.length === 2 && parts[0] && parts[1]) return { name: `mcp__${parts[0]}__${parts[1]}`, input: args };
            if (parts.length === 1 && parts[0] && parts[0] !== 'tool_call') return kiroTool(parts[0], args);
            break;
        }
    }
    return { name, input: a };
}

/** What the person sent in a user event, null for those Kiro adds itself: their text (displayText when Kiro expanded it) and pictures. */
function userBlocks(p: Record<string, unknown>): Record<string, unknown>[] | null {
    const k = obj(obj(p._meta).kiro);
    if (k.syntheticUserMessageReason || k.notification) return null;
    const text = str(k.displayText).trim() ? str(k.displayText) : str(p.content);
    const out: Record<string, unknown>[] = text.trim() ? [{ type: 'text', text }] : [];
    for (const im of Array.isArray(p.images) ? p.images.map(obj) : []) {
        if (str(im.data) && str(im.mimeType)) out.push({ type: 'image', source: { type: 'base64', media_type: im.mimeType, data: im.data } });
    }
    return out.length ? out : null;
}

const WANTED = /"payload":\{"type":"(?:user|assistant|tool_call|tool_result)"/;

/** Kiro's events in `text` (whole lines) as transcript lines, oldest first. */
export function kiroLines(text: string, session: string, cwd?: string, model?: string, effort?: string): KiroLine[] {
    const out: KiroLine[] = [];
    for (const raw of text.split('\n')) {
        // Hooks, metadata and notes are most of a session: skipped before parsing.
        if (!raw.trim() || (raw.includes('"payload":{"type":"') && !WANTED.test(raw))) continue;
        let e: Record<string, unknown>;
        try {
            e = obj(JSON.parse(raw));
        } catch {
            continue;
        }
        const id = str(e.id);
        if (!id) continue;
        const key = `${session}:${id}`;
        const p = obj(e.payload);
        const line = (type: string, message: Record<string, unknown>) => ({
            type,
            uuid: key,
            timestamp: str(e.timestamp) || undefined,
            sessionId: session,
            cwd: cwd || undefined,
            message,
        });
        const assistant = (block: Record<string, unknown>) =>
            out.push({
                key,
                line: { ...line('assistant', { role: 'assistant', model: model || undefined, content: [block] }), ...(effort ? { effort } : {}) },
            });
        switch (p.type) {
            case 'user': {
                const content = userBlocks(p);
                if (content) out.push({ key, line: line('user', { role: 'user', content }) });
                break;
            }
            case 'assistant': {
                const text = str(p.content);
                if (!text.trim()) break;
                if (p.operationType === 'Reasoning') assistant({ type: 'thinking', thinking: text });
                else if (p.operationType === 'Say') assistant({ type: 'text', text });
                // The summary a compaction left: the chat says the context was compacted.
                else if (p.operationType === 'Summary') out.push({ key, line: { ...line('user', { role: 'user', content: text }), isCompactSummary: true } });
                break;
            }
            case 'tool_call': {
                const call = str(p.toolCallId);
                if (!call) break;
                const t = kiroTool(str(p.toolName), obj(p.args));
                assistant({ type: 'tool_use', id: call, name: t.name, input: t.input });
                break;
            }
            case 'tool_result': {
                const call = str(p.toolCallId);
                if (!call) break;
                const block: Record<string, unknown> = { type: 'tool_result', tool_use_id: call, content: str(p.content) };
                if (p.success === false) block.is_error = true;
                out.push({ key, line: line('user', { role: 'user', content: [block] }) });
                break;
            }
        }
    }
    return out;
}

/** How much of each session's messages.jsonl its copy has, and the keys of its lines, by copy. */
const read = new Map<string, { from: number; keys: Set<string> }>();

/**
 * A transcript-shaped copy of a Kiro CLI session, brought up to date: the
 * lines of messages.jsonl it has not read yet are added at its end. Null
 * when Kiro has no such session or the copy can't be written.
 */
export function kiroHistoryCopy(id: string, sessions = kiroSessionsDir(), dir = kiroCopiesDir()): string | null {
    const src = kiroSessionDir(id, sessions);
    if (!src) return null;
    const file = path.join(dir, `${id}.jsonl`);
    const msgs = path.join(src, 'messages.jsonl');
    let size = 0;
    try {
        size = fs.statSync(msgs).size;
    } catch {
        /* none yet: an empty copy */
    }
    let known = read.get(file);
    const there = fs.existsSync(file);
    if (known && known.from === size && there) return file;
    // A copy not read into before (Alma started again), gone, or of a file that
    // shrank is read again from the start; the keys it has keep it from doubling.
    if (!known || size < known.from || !there) {
        const keys = new Set<string>();
        if (there) {
            for (const l of fs.readFileSync(file, 'utf8').split('\n')) {
                try {
                    const k = obj(JSON.parse(l)).uuid;
                    if (typeof k === 'string') keys.add(k);
                } catch {
                    /* skip */
                }
            }
        }
        known = { from: 0, keys };
    }
    try {
        let text = '';
        if (size > known.from) {
            const fd = fs.openSync(msgs, 'r');
            try {
                const buf = Buffer.alloc(size - known.from);
                fs.readSync(fd, buf, 0, buf.length, known.from);
                // The line still being written waits for its newline.
                text = buf.subarray(0, buf.lastIndexOf(0x0a) + 1).toString('utf8');
            } finally {
                fs.closeSync(fd);
            }
        }
        const info = infoOf(src);
        const ws = Array.isArray(info.workspacePaths) ? info.workspacePaths : [];
        const add = kiroLines(text, id, str(ws[0]), str(info.modelId), str(info.effortLevel)).filter(l => !known!.keys.has(l.key));
        fs.mkdirSync(dir, { recursive: true });
        if (!there) fs.writeFileSync(file, '');
        if (add.length) fs.appendFileSync(file, `${add.map(l => JSON.stringify(l.line)).join('\n')}\n`);
        for (const l of add) known.keys.add(l.key);
        known.from += Buffer.byteLength(text);
        read.delete(file);
        read.set(file, known);
        if (read.size > 64) read.delete(read.keys().next().value as string);
        return file;
    } catch {
        return null;
    }
}

const inDir = new Map<string, { at: number; id: string | null }>();

/** `kiroSessionIn`, looked up again at most every two seconds per folder. */
export function kiroSessionFor(cwd: string, since = 0, sessions = kiroSessionsDir(), now = Date.now()): string | null {
    if (!cwd) return null;
    const key = `${sessions}\0${cwd}\0${since}`;
    const known = inDir.get(key);
    if (known && now - known.at < 2_000) return known.id;
    const id = kiroSessionIn(cwd, since, sessions);
    inDir.set(key, { at: now, id });
    if (inDir.size > 64) inDir.delete(inDir.keys().next().value as string);
    return id;
}
