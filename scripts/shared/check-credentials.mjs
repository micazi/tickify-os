import { spawnSync } from 'node:child_process';

const credentials = [
  ['private key', /-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----/u],
  ['GitHub token', /\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{50,})\b/u],
  ['AWS access key ID', /\b(?:AKIA|ASIA)[A-Z0-9]{16}\b/u],
  ['Slack token', /\bxox[baprs]-[A-Za-z0-9-]{15,}\b/u],
  ['Stripe live secret', /\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b/u],
  ['OpenAI API key', /\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_-]{30,}\b/u],
  ['Google API key', /\bAIza[0-9A-Za-z_-]{35}\b/u],
  ['npm access token', /\bnpm_[A-Za-z0-9]{36}\b/u],
];

function git(args) {
  const result = spawnSync('git', args, {
    stdio: ['ignore', 'pipe', 'ignore'],
    maxBuffer: 64 * 1024 * 1024,
  });
  if (result.error || result.status !== 0) {
    throw new Error('Could not read the staged Git contents.');
  }
  return result.stdout;
}

function privatePath(path) {
  const parts = path.toLowerCase().split('/');
  return parts.some(part => part === '.scripts' || part.startsWith('.scripts.') ||
    (part !== '.env.example' && (part.endsWith('.env') || part.startsWith('.env.'))) ||
    /\.db(?:-wal|-shm)?$/u.test(part));
}

function checkCredentials() {
  const entries = git([
    'diff', '--cached', '--raw', '--no-abbrev', '--no-renames', '--no-relative',
    '--no-ext-diff', '--ignore-submodules=none', '--diff-filter=ACMTU', '-z', '--',
  ]).toString('utf8').split('\0');
  if (entries.pop() !== '' || entries.length % 2 !== 0) {
    throw new Error('Git returned an invalid list of staged changes.');
  }

  for (let index = 0; index < entries.length; index += 2) {
    const fields = entries[index].match(/^:[0-7]{6} ([0-7]{6}) [0-9a-f]+ ([0-9a-f]+) ([ACMTU])$/u);
    const path = entries[index + 1];
    if (!fields || !path || fields[3] === 'U') {
      throw new Error('Git returned an invalid or unresolved staged entry.');
    }
    const [, mode, oid] = fields;
    const label = JSON.stringify(path)
      .replace(/[\u007f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]/gu, character =>
        '\\u' + character.charCodeAt(0).toString(16).padStart(4, '0'));
    if (privatePath(path)) {
      console.error(`check-credentials: forbidden staged file ${label}.`);
      process.exitCode = 1;
      continue;
    }
    if (mode === '160000') continue;

    const blob = git(['cat-file', 'blob', oid]);
    if (blob.includes(0)) continue;
    const contents = blob.toString('utf8');
    for (const [kind, pattern] of credentials) {
      if (pattern.test(contents)) {
        console.error(`check-credentials: potential ${kind} in staged file ${label}.`);
        process.exitCode = 1;
      }
    }
  }
}

try {
  if (process.argv.length !== 2) {
    throw new Error('Usage: node scripts/shared/check-credentials.mjs');
  }
  checkCredentials();
} catch (error) {
  console.error(`check-credentials: ${error.message}`);
  process.exitCode = 1;
}
