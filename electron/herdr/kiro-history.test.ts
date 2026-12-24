import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { kiroTurn } from './core-status';
import { kiroBucket, kiroHistoryCopy, kiroResumeId, kiroSessionIn, kiroSessionLockedBy, kiroTool } from './kiro-history';
import { HerdrTranscript } from './transcript';

const ID = 'sess_12fa4572-2304-4d5a-8be7-0e3b2dcc8b89';
const CWD = '/work/app';

let root: string;
let sessions: string;
let dir: string;

const ev = (id: string, payload: Record<string, unknown>) => `${JSON.stringify({ id, timestamp: '2026-12-20T10:00:00Z', payload })}\n`;

const MESSAGES = [
    ev('e1', { type: 'session_start' }),
    ev('e2', { type: 'user', content: 'expanded prompt', _meta: { kiro: { displayText: 'Sum a.txt' } } }),
    ev('e3', { type: 'user', content: 'continue', _meta: { kiro: { syntheticUserMessageReason: 'continue' } } }),
    ev('e4', { type: 'turn_start' }),
    ev('e5', { type: 'assistant', operationType: 'Reasoning', content: 'Read it first.' }),
    ev('e6', { type: 'tool_call', toolCallId: 'c1', toolName: 'execute_bash', args: { command: 'cat a.txt' } }),
    ev('e7', { type: 'tool_result', toolCallId: 'c1', content: 'alpha=1', success: true }),
    ev('e8', { type: 'tool_call', toolCallId: 'c2', toolName: 'str_replace', args: { path: '/work/app/a.txt', oldStr: '1', newStr: '2' } }),
    ev('e9', { type: 'tool_result', toolCallId: 'c2', content: 'no match', success: false }),
    ev('e10', { type: 'ContextualHookInvoked' }),
    ev('e11', { type: 'assistant', operationType: 'Say', content: 'The sum is **1**.' }),
    ev('e12', { type: 'turn_end' }),
].join('');

beforeEach(() => {
    root = fs.mkdtempSync(path.join(os.tmpdir(), 'kiro-history-'));
    sessions = path.join(root, 'sessions');
    dir = path.join(sessions, kiroBucket(CWD, false), ID);
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, 'session.json'), JSON.stringify({ workspacePaths: [CWD], modelId: 'claude-opus-5.5', effortLevel: 'high' }));
    fs.writeFileSync(path.join(dir, 'messages.jsonl'), MESSAGES);
});

afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

describe('kiro-history', () => {
    it('buckets a folder as Kiro hashes it', () => {
        expect(kiroBucket('/tmp/kiro-acp-ws-test', false)).toBe('82d2db79d1438e2e');
        expect(kiroBucket('/tmp//kiro-acp-ws-test/', false)).toBe('82d2db79d1438e2e');
        expect(kiroBucket('C:\\Work\\App', true)).toBe(kiroBucket('c:/work/app', true));
    });

    it('maps its tools to Claude Code’s', () => {
        expect(kiroTool('tool_call', { tool_id: 'tool::remote_web_search', arguments: { query: 'q' } })).toEqual({ name: 'WebSearch', input: { query: 'q' } });
        expect(kiroTool('tool_call', { tool_id: 'codegraph::codegraph_explore', arguments: { query: 'x' } }).name).toBe('mcp__codegraph__codegraph_explore');
    });

    it('reads a session as a chat, adding only what is new', () => {
        const copies = path.join(root, 'copies');
        const file = kiroHistoryCopy(ID, sessions, copies)!;
        const t = new HerdrTranscript(file, null, false, 'kiro');
        const { items } = t.readBefore(-1, 100);
        expect(items.map(i => (i.kind === 'tool' ? `tool:${i.tool?.name}` : i.kind))).toEqual(['user', 'thinking', 'tool:Bash', 'tool:Edit', 'assistant']);
        expect(items[0].text).toBe('Sum a.txt');
        const settings = t.agentSettings();
        expect(settings.model).toBe('claude-opus-5.5');
        expect(settings.cwd).toBe(CWD);

        const before = fs.readFileSync(file, 'utf8');
        fs.appendFileSync(path.join(dir, 'messages.jsonl'), '{"id":"e13","payload":{"type":"user","content":"more');
        kiroHistoryCopy(ID, sessions, copies);
        expect(fs.readFileSync(file, 'utf8')).toBe(before);
        fs.appendFileSync(path.join(dir, 'messages.jsonl'), '"}}\n');
        kiroHistoryCopy(ID, sessions, copies);
        const after = fs.readFileSync(file, 'utf8');
        expect(after.startsWith(before)).toBe(true);
        expect(after.split('\n').filter(Boolean)).toHaveLength(before.split('\n').filter(Boolean).length + 1);
        expect(kiroHistoryCopy('sess_../../etc', sessions, copies)).toBeNull();
    });

    it('finds a pane’s session by its folder, lock or command line', () => {
        expect(kiroSessionIn(CWD, 0, sessions, false)).toBe(ID);
        expect(kiroSessionIn(CWD, Date.now() + 60_000, sessions, false)).toBeNull();
        fs.writeFileSync(path.join(dir, '.lock'), JSON.stringify({ pid: 1100 }));
        expect(kiroSessionLockedBy(CWD, pid => pid === 1100, sessions, false)).toBe(ID);
        expect(kiroSessionLockedBy(CWD, pid => pid === 77, sessions, false)).toBeNull();
        expect(kiroResumeId(['kiro-cli', 'chat', '--resume-id', ID])).toBe(ID);
        expect(kiroResumeId([`--resume-id=${ID}`])).toBe(ID);
        expect(kiroResumeId(['--resume-id', 'bad'])).toBeNull();
    });

    it('reads its turn from messages.jsonl', () => {
        const l = (type: string) => JSON.stringify({ id: 'x', payload: { type } });
        expect(kiroTurn([l('turn_start'), l('assistant'), l('turn_end'), l('session_start')])?.state).toBe('done');
        expect(kiroTurn([l('turn_end'), l('user'), l('turn_start')])?.state).toBe('working');
        expect(kiroTurn([l('turn_start'), l('tool_call'), l('pending_interaction')])).toEqual({ state: 'working', toolPending: true });
        expect(kiroTurn([l('session_start')])).toBeNull();
    });
});
