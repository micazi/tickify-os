import { spawnSync } from 'node:child_process';
import {
  closeSync, fsyncSync, linkSync, lstatSync, realpathSync, mkdirSync, mkdtempSync, openSync, readFileSync,
  renameSync, rmSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const script = name => fileURLToPath(new URL(name, import.meta.url));
const usage = `Usage:
  node scripts/commit.mjs '<Conventional Commit subject>'
  node scripts/commit.mjs --type <type> --message <description> [--scope <scope>] [--breaking]
  node scripts/commit.mjs --release [--remote <name>]`;

function readOptions(args) {
  const { values, positionals, tokens } = parseArgs({
    args,
    allowPositionals: true,
    tokens: true,
    options: {
      help: { type: 'boolean', short: 'h' },
      type: { type: 'string' },
      message: { type: 'string' },
      scope: { type: 'string' },
      breaking: { type: 'boolean' },
      release: { type: 'boolean' },
      remote: { type: 'string' },
    },
  });
  const options = tokens.filter(token => token.kind === 'option');
  if (new Set(options.map(token => token.name)).size !== options.length) {
    throw new Error('Commit options may only be supplied once.');
  }
  if (values.help && args.length === 1) return { help: true };
  if (values.release) {
    if (positionals.length !== 0 || options.some(({ name }) => !['release', 'remote'].includes(name))) {
      throw new Error('--release accepts only an optional --remote <name>.');
    }
    if (values.remote === '') throw new Error('--remote requires a configured remote name.');
    return { release: true, remote: values.remote };
  }
  if (positionals.length === 1 && options.length === 0) {
    return { subject: positionals[0] };
  }
  if (positionals.length || values.help || values.remote !== undefined || !values.type || !values.message) {
    throw new Error('Provide one quoted subject or both --type and --message. Run with --help for usage.');
  }
  if (!/^[a-z]+$/u.test(values.type)) throw new Error('--type requires a lowercase commit type.');
  if (values.scope !== undefined && !/^[a-z0-9]+(?:[-._/][a-z0-9]+)*$/u.test(values.scope)) {
    throw new Error('--scope requires a valid lowercase scope.');
  }
  return { subject: `${values.type}${values.scope ? `(${values.scope})` : ''}${values.breaking ? '!' : ''}: ${values.message}` };
}

function command(program, args, { cwd, env = process.env, output = false, optional = false, input, encoding = 'utf8' } = {}) {
  const result = spawnSync(program, args, {
    cwd, env, input, encoding, maxBuffer: 16 * 1024 * 1024,
    stdio: [input === undefined ? 'ignore' : 'pipe', output ? 'pipe' : 'inherit', optional ? 'ignore' : 'inherit'],
  });
  if (result.error) throw result.error;
  if (result.status === 0) return output ? result.stdout : undefined;
  if (optional && result.status === 1) return undefined;
  throw new Error(`${program} ${args[0]} failed (${result.signal ?? result.status}).`);
}

function readFileIfPresent(path) {
  try {
    return readFileSync(path);
  } catch (error) {
    if (error.code === 'ENOENT') return undefined;
    throw error;
  }
}

function sameBytes(left, right) {
  return left === undefined ? right === undefined : right !== undefined && left.equals(right);
}

const semver = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([a-z0-9-]+(?:\.[a-z0-9-]+)*))?(?:\+([a-z0-9-]+(?:\.[a-z0-9-]+)*))?$/iu;
const numeric = /^\d+$/u;

function releaseVersion(value) {
  const raw = value.trim();
  const parts = semver.exec(raw);
  if (!parts || parts[4]?.split('.').some(part => /^0\d+$/u.test(part))) return undefined;
  return {
    base: raw.split('+', 1)[0],
    numbers: parts.slice(1, 4).map(BigInt),
    prerelease: parts[4]?.split('.') ?? [],
  };
}

function compareVersion(left, right) {
  for (let index = 0; index < 3; index += 1) {
    if (left.numbers[index] !== right.numbers[index]) {
      return left.numbers[index] > right.numbers[index] ? 1 : -1;
    }
  }
  if (!left.prerelease.length || !right.prerelease.length) {
    return Number(!left.prerelease.length) - Number(!right.prerelease.length);
  }
  for (let index = 0; index < Math.min(left.prerelease.length, right.prerelease.length); index += 1) {
    const a = left.prerelease[index];
    const b = right.prerelease[index];
    if (a === b) continue;
    const aNumeric = numeric.test(a);
    const bNumeric = numeric.test(b);
    if (aNumeric && bNumeric) return BigInt(a) > BigInt(b) ? 1 : -1;
    if (aNumeric !== bNumeric) return aNumeric ? -1 : 1;
    return a > b ? 1 : -1;
  }
  return left.prerelease.length - right.prerelease.length;
}

function prepareRelease(git, readGit, root, head, remote) {
  const version = releaseVersion(readGit(['show', ':VERSION']));
  if (!version) throw new Error('Stage a valid SemVer in VERSION before committing a release.');

  const assertAdvances = (raw, source) => {
    const previous = releaseVersion(raw);
    if (previous && compareVersion(version, previous) <= 0) {
      throw new Error(`Release ${version.base} must advance ${source} (${previous.base}).`);
    }
  };
  const lastRelease = head ? readGit(['log', '-1', '--format=%H', '--grep=^release: ', head]).trim() : '';
  if (head && readGit(['ls-tree', head, '--', 'VERSION'])) {
    assertAdvances(readGit(['show', `${head}:VERSION`]), 'the version at HEAD');
  }
  if (lastRelease) {
    const subject = readGit(['show', '-s', '--format=%s', lastRelease]);
    const previous = /^release: ([^:\s]+)/u.exec(subject);
    if (previous) assertAdvances(previous[1], 'the previous release');
  }
  for (const tag of readGit(['tag', '--list', 'v*']).trim().split('\n')) {
    assertAdvances(tag.slice(1), 'a local release tag');
  }
  if (remote !== undefined) {
    if (!readGit(['remote']).trim().split('\n').includes(remote)) {
      throw new Error(`Unknown Git remote ${JSON.stringify(remote)}.`);
    }
    const refs = readGit(['ls-remote', '--refs', '--tags', '--', remote, 'v*']);
    for (const line of refs.trim().split('\n')) {
      const ref = line.split('\t')[1];
      if (ref?.startsWith('refs/tags/v')) assertAdvances(ref.slice('refs/tags/v'.length), 'a remote release tag');
    }
  }

  const changelog = 'CHANGELOG.md';
  const indexEntry = readGit(['ls-files', '--stage', '--', changelog]);
  const mode = /^((?:100644|100755)) [0-9a-f]+ 0\t/u.exec(indexEntry)?.[1];
  if (indexEntry && !mode) throw new Error('Stage CHANGELOG.md as a regular file before creating a release.');
  const original = mode ? git(['show', `:${changelog}`], { output: true, encoding: null }) : undefined;
  const heading = `## ${version.base}`;
  const hasHeading = original?.toString('utf8').split(/\r?\n/u)
    .some(line => line === heading || line.startsWith(`${heading}: `));
  if (hasHeading) return { version: version.base };

  const entries = [];
  const range = lastRelease ? `${lastRelease}..${head}` : head;
  if (range) {
    for (const subject of readGit(['log', '--no-merges', '--format=%s', range]).split('\n')) {
      const match = /^(feat|fix|test|docs|style|perf|chore|refactor)(\([^)]+\))?(!)?: (.+)$/u.exec(subject);
      if (match) entries.push(`- **${(match[1] + (match[2] ?? '')).toUpperCase()}${match[3] ?? ''}**: ${match[4]}`);
    }
  }

  const prefix = [heading, entries.join('\n')].filter(Boolean).join('\n\n');
  const content = original?.length
    ? Buffer.concat([Buffer.from(`${prefix}\n\n`), original])
    : Buffer.from(`${prefix}\n`);
  const blob = git(['hash-object', '-w', '--stdin'], { output: true, input: content }).trim();
  git(['update-index', '--add', '--cacheinfo', mode ?? '100644', blob, changelog]);

  return {
    version: version.base,
    updateChangelog: { path: join(root, changelog), original, content },
  };
}

function refreshChangelog({ path, original, content }) {
  // Leave a partially staged or otherwise edited working changelog intact.
  const file = lstatSync(path, { throwIfNoEntry: false });
  if ((file && !file.isFile()) || !sameBytes(readFileIfPresent(path), original)) return;
  const temp = mkdtempSync(join(dirname(path), '.changelog-'));
  try {
    const replacement = join(temp, 'CHANGELOG.md');
    writeFileSync(replacement, content, { mode: file?.mode });
    if (file) {
      if (sameBytes(readFileIfPresent(path), original)) renameSync(replacement, path);
    } else {
      try {
        linkSync(replacement, path);
      } catch (error) {
        if (error.code !== 'EEXIST') throw error;
      }
    }
  } finally {
    rmSync(temp, { recursive: true, force: true });
  }
}

function commit(options) {
  const root = realpathSync(script('..'));
  const initialGit = (args, settings) => command('git', args, { cwd: root, ...settings });
  if (initialGit(['rev-parse', '--show-toplevel'], { output: true }).replace(/\n$/u, '') !== root) {
    throw new Error('Initialize the Tickify OS Git checkout first.');
  }
  const index = initialGit(['rev-parse', '--path-format=absolute', '--git-path', 'index'], {
    output: true,
  }).replace(/\n$/u, '');
  const headAt = () => initialGit(['rev-parse', '--verify', '--quiet', 'HEAD'], { output: true, optional: true })?.trim();
  const branchAt = () => initialGit(['symbolic-ref', '--quiet', 'HEAD'], { output: true, optional: true })?.trim();
  const head = headAt();
  const branch = branchAt();
  const originalIndex = readFileIfPresent(index);
  const temp = mkdtempSync(join(tmpdir(), 'tickify-commit-'));
  try {
    const candidateIndex = join(temp, 'index');
    if (originalIndex) writeFileSync(candidateIndex, originalIndex);
    const env = { ...process.env, GIT_INDEX_FILE: candidateIndex };
    const git = (args, settings) => initialGit(args, { env, ...settings });
    const readGit = args => git(args, { output: true });
    const release = options.release ? prepareRelease(git, readGit, root, head, options.remote) : undefined;
    const subject = release ? `release: ${release.version}` : options.subject;
    if (/[\r\n\u2028\u2029]/u.test(subject)) throw new Error('Provide a single commit subject line.');

    const runCheck = (name, args = []) => command(process.execPath, [script('shared/' + name), ...args], { cwd: root, env });
    runCheck('check-commit-message.mjs', [
      ...(release ? ['--release-version', release.version] : []), `--message=${subject}`,
    ]);
    runCheck('check-staged-files.mjs');
    runCheck('check-credentials.mjs');

    const tree = readGit(['write-tree']).trim();
    if (head && tree === readGit(['rev-parse', `${head}^{tree}`]).trim()) {
      throw new Error('There are no staged changes to commit.');
    }
    const snapshot = join(temp, 'source');
    mkdirSync(snapshot);
    git(['checkout-index', '--all', '--ignore-skip-worktree-bits', `--prefix=${snapshot}/`]);
    const verifyEnv = { ...process.env };
    for (const name of readGit(['rev-parse', '--local-env-vars']).trim().split('\n')) delete verifyEnv[name];
    command('sh', [script('test.sh'), snapshot], { cwd: snapshot, env: verifyEnv });

    const lock = `${index}.lock`;
    const fd = openSync(lock, 'wx');
    let promoted = false;
    try {
      if (!sameBytes(readFileIfPresent(index), originalIndex) || headAt() !== head || branchAt() !== branch ||
          readGit(['write-tree']).trim() !== tree) {
        throw new Error('Git changed during verification. Review the staged files and retry.');
      }

      // Prepare the verified index for an atomic replacement after Git accepts the commit.
      writeFileSync(fd, readFileSync(candidateIndex));
      fsyncSync(fd);
      git(['commit', '-m', subject], {
        env: {
          ...env,
          TICKIFY_EXPECTED_COMMIT_TREE: tree,
          ...(release ? { TICKIFY_CHANGELOG_AMENDING: '1' } : {}),
        },
      });
      renameSync(lock, index);
      promoted = true;
    } finally {
      closeSync(fd);
      if (!promoted) rmSync(lock, { force: true });
    }
    if (release?.updateChangelog) {
      try {
        refreshChangelog(release.updateChangelog);
      } catch (error) {
        throw new Error(`The release was committed, but could not update the working CHANGELOG.md: ${error.message}`);
      }
    }
  } finally {
    rmSync(temp, { recursive: true, force: true });
  }
}

try {
  const options = readOptions(process.argv.slice(2));
  if (options.help) console.log(usage);
  else commit(options);
} catch (error) {
  console.error(`commit: ${error.message}`);
  process.exitCode = 1;
}
