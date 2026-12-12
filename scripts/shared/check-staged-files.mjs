import { spawnSync } from 'node:child_process';
import { parseArgs } from 'node:util';

const help = `Usage: node scripts/shared/check-staged-files.mjs [options] [<path> ...]

Checks added, copied, modified, renamed-to, and type-changed paths in Git's
index. With no paths, checks the whole index. Each optional path selects a
literal repository-root-relative file or directory, even from a subdirectory.
Use Git's / path separator. Use -- before paths beginning with a dash.

Disallowed by default at any depth, regardless of case:
  .local              A .local path or any of its descendants
  .scripts            A .scripts path or any of its descendants
  .secret, .secret.*  Secret inputs and their descendants
  .secrets            A .secrets path or any of its descendants
  .secrets.*          A path with a .secrets. prefix or any of its descendants

Other paths, including .env and .vars, are allowed unless denied explicitly.
Staged deletions are allowed. Unresolved index entries fail the check.
This is a path check. It does not inspect file contents for credentials.

Options:
  --deny-path <path>  Deny a literal repository-root-relative file or directory.
                      Matches are case-sensitive. May be repeated.
  --help              Show this rundown.

Examples:
  node scripts/shared/check-staged-files.mjs
  node scripts/shared/check-staged-files.mjs --deny-path config/private.env src config`;

function repoPath(value) {
  const parts = value.split('/');
  if (value.startsWith('/') || /^[a-z]:[/\\]/iu.test(value) || parts.includes('..') || value.includes('\0')) {
    throw new Error('Paths must be literal paths relative to the repository root, without .. components.');
  }

  const path = parts.filter(part => part && part !== '.').join('/');
  if (!path) {
    throw new Error('Provide a file or directory path relative to the repository root.');
  }

  // Preserve Git's raw path bytes for literal matching, including non-UTF-8 names.
  return Buffer.from(path, 'utf8').toString('latin1');
}

function containsPath(parent, path) {
  return path === parent || path.startsWith(`${parent}/`);
}

function protectedPath(path) {
  const parts = path.toLowerCase().split('/');
  return parts.some(part => part === '.local' || part === '.scripts' ||
    part === '.secret' || part.startsWith('.secret.') ||
    part === '.secrets' || part.startsWith('.secrets.'));
}

function quotePath(path) {
  return JSON.stringify(Buffer.from(path, 'latin1').toString('utf8'))
    .replace(/[\u007f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]/gu, character =>
      `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`);
}

function checkIndex(scopes, denyPaths) {
  // Keep Git in the caller's cwd so hook-provided relative index paths still work.
  const result = spawnSync('git', [
    'diff', '--cached', '--name-status', '--no-renames', '--no-relative',
    '--no-ext-diff', '--ignore-submodules=none', '--diff-filter=ACMRTU', '-z', '--',
  ], { stdio: ['ignore', 'pipe', 'ignore'], maxBuffer: 64 * 1024 * 1024 });
  if (result.error || result.status !== 0) {
    throw new Error('Could not read the staged Git paths. Run from a Git working tree with a readable index.');
  }

  const fields = result.stdout.toString('latin1').split('\0');
  if (fields.pop() !== '' || fields.length % 2 !== 0) {
    throw new Error('Git returned an invalid list of staged paths.');
  }

  for (let index = 0; index < fields.length; index += 2) {
    const status = fields[index];
    const path = fields[index + 1];
    if (status === 'U') {
      console.error(`check-staged-files: Unresolved index entry ${quotePath(path)}.`);
      process.exitCode = 1;
    } else if (!/^[ACMT]$/u.test(status) || !path) {
      throw new Error('Git returned an invalid staged path or status.');
    } else if ((scopes.length === 0 || scopes.some(scope => containsPath(scope, path))) &&
      (protectedPath(path) || denyPaths.some(denied => containsPath(denied, path)))) {
      console.error(`check-staged-files: Disallowed staged path ${quotePath(path)}.`);
      process.exitCode = 1;
    }
  }
}

function main() {
  let args;
  try {
    args = parseArgs({
      allowPositionals: true,
      options: {
        help: { type: 'boolean' },
        'deny-path': { type: 'string', multiple: true },
      },
    });
  } catch {
    throw new Error('Invalid arguments. Run with --help for usage.');
  }

  if (args.values.help) {
    console.log(help);
    return;
  }

  checkIndex(args.positionals.map(repoPath), (args.values['deny-path'] ?? []).map(repoPath));
}

try {
  main();
} catch (error) {
  console.error(`check-staged-files: ${error.message}`);
  process.exitCode = 1;
}
