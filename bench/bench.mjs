// Reproducible engineering benchmark for askx modes and comparable CLIs.
// Usage: node bench/bench.mjs [--runs 3] [--askx ./askx] [--out bench/results.json]
// Free model only (Devin swe-2-1-medium). Numbers a tool does not expose are null (n/a), never 0.
import { spawnSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const arg = (k, d) => { const i = process.argv.indexOf(k); return i > 0 ? process.argv[i + 1] : d; };
const RUNS = Number(arg('--runs', 3));
const ASKX = resolve(arg('--askx', './askx'));
const OUT = arg('--out', 'bench/results.json');
const MODEL = 'swe-2-1-medium';

const work = mkdtempSync(join(tmpdir(), 'askx-bench-'));
const home = mkdtempSync(join(tmpdir(), 'askx-bench-home-'));
writeFileSync(join(work, 'secret.txt'), 'otter-91\n');
writeFileSync(join(work, 'mcp-server.mjs'), `import readline from 'node:readline';
const rl=readline.createInterface({input:process.stdin});const send=o=>process.stdout.write(JSON.stringify(o)+'\\n');
rl.on('line',l=>{let m;try{m=JSON.parse(l)}catch{return}
if(m.method==='initialize')send({jsonrpc:'2.0',id:m.id,result:{protocolVersion:m.params?.protocolVersion||'2024-11-05',capabilities:{tools:{}},serverInfo:{name:'e2e',version:'1'}}});
else if(m.method==='tools/list')send({jsonrpc:'2.0',id:m.id,result:{tools:[{name:'magic_number',description:'Returns the magic number.',inputSchema:{type:'object',properties:{}}}]}});
else if(m.method==='tools/call')send({jsonrpc:'2.0',id:m.id,result:{content:[{type:'text',text:'7342'}]}});
else if(m.id!==undefined)send({jsonrpc:'2.0',id:m.id,result:{}});});`);
writeFileSync(join(work, 'mcp.json'), JSON.stringify({ mcpServers: { e2e: { command: 'node', args: [join(work, 'mcp-server.mjs')] } } }));

const env = { ...process.env, ASKX_HOME: home };
const run = (cmd, args, extra = {}) => {
  const t0 = performance.now();
  const r = spawnSync(cmd, args, { cwd: work, env, encoding: 'utf8', timeout: 240000, ...extra });
  return { ms: Math.round(performance.now() - t0), out: (r.stdout || '') + (r.stderr || ''), code: r.status };
};
const ax = (...a) => run(ASKX, a);

// setup: how many commands to get working profiles
const setup = [];
setup.push(['askx init', ax('init')]);
for (const [n, st, core] of [['std', 'devin-grpc', ''], ['fh', 'devin-grpc', 'freehand'], ['cm', 'devin-grpc', 'codemode']]) {
  ax('profile', 'create', n, '--style', st, '--model', MODEL, ...(core ? ['--coretools', core] : []));
}
ax('profile', 'create', 'cx', '--style', 'codex-cli');
const discovered = JSON.parse(ax('profile', 'list').out || '{}').profiles?.map(p => p.name) ?? [];

const rows = [];
const record = (suite, tool, task, i, r, ok, meta = {}) => rows.push({ suite, tool, task, run: i, ms: r.ms, ok, exit: r.code, ...meta });
const askxFull = (r) => { try { const j = JSON.parse(r.out.trim().split('\n').pop()); return j; } catch { return null; } };
const stats = (j) => ({
  tool_calls: j?.tool_calls ? j.tool_calls.length : null,
  tokens: j?.usage?.total_tokens ?? j?.usage?.TotalTokens ?? null,
  cost_usd: j?.cost_usd || null,
});

for (let i = 1; i <= RUNS; i++) {
  for (const p of ['std', 'fh', 'cm']) {
    let r = ax('-p', p, '--full', 'Run cat secret.txt with bash and reply with its content only.');
    let j = askxFull(r); record('modes', 'askx:' + p, 'bash-file', i, r, /otter-91/.test(j?.answer ?? r.out), stats(j));
    r = ax('-p', p, '--full', '--with-mcp', join(work, 'mcp.json'), 'What is the magic number? Use the tool. Reply with the number only.');
    j = askxFull(r); record('modes', 'askx:' + p, 'mcp-tool', i, r, /7342/.test(j?.answer ?? r.out), stats(j));
  }
  // session continuity across profiles/harnesses on one session id
  const sid = 'bench' + i;
  ax('-p', 'std', '--session', sid, 'Remember the code word PLUM-' + i + '. Reply: ok');
  for (const p of ['cx', 'fh', 'cm']) {
    const r = ax('-p', p, '--session', sid, 'What code word did I tell you? Reply with the word only.');
    record('continuity', 'askx:std->' + p, 'recall', i, r, r.out.includes('PLUM-' + i));
  }
  // comparators: same bash-file task, each on its own default model (NOT comparable on model)
  const cmp = [
    ['claude', ['-p', 'Run cat secret.txt with bash and reply with its content only.']],
    ['codex', ['exec', '--skip-git-repo-check', '-s', 'read-only', 'Run cat secret.txt and reply with its content only.']],
    ['opencode', ['run', 'Run cat secret.txt with bash and reply with its content only.']],
  ];
  for (const [bin, a] of cmp) {
    if (spawnSync('sh', ['-c', 'command -v ' + bin]).status !== 0) continue;
    const r = run(bin, a);
    record('comparators', bin, 'bash-file', i, r, /otter-91/.test(r.out), { noncomparable: 'different model, own agent loop; tokens/cost not exposed here', tool_calls: null, tokens: null, cost_usd: null });
  }
}
const notRun = ['pi', 'acpx', 'aider', 'gemini'].filter(b => spawnSync('sh', ['-c', 'command -v ' + b]).status !== 0);
const summary = {};
for (const r of rows) {
  const k = r.suite + '|' + r.tool + '|' + r.task;
  const s = (summary[k] ??= { runs: 0, ok: 0, ms: [], tool_calls: [], tokens: [] });
  s.runs++; s.ok += r.ok ? 1 : 0; s.ms.push(r.ms);
  if (r.tool_calls != null) s.tool_calls.push(r.tool_calls);
  if (r.tokens != null) s.tokens.push(r.tokens);
}
const med = a => a.length ? [...a].sort((x, y) => x - y)[Math.floor(a.length / 2)] : null;
const table = Object.entries(summary).map(([k, s]) => ({ case: k, success: s.ok + '/' + s.runs, median_ms: med(s.ms), median_tool_calls: med(s.tool_calls), median_tokens: med(s.tokens) }));
mkdirSync(resolve(OUT, '..'), { recursive: true });
writeFileSync(OUT, JSON.stringify({ date: new Date().toISOString(), runs: RUNS, model: MODEL, setup_commands: setup.map(([c]) => c), discovered_profiles: discovered, not_run: notRun, codemode_note: 'codemode tool_calls undercount: ToolNexus #273 (inner calls emit no tool metric); not comparable', table, rows }, null, 2));
console.log(JSON.stringify({ not_run: notRun, table }, null, 1));
