import { readFileSync } from 'node:fs';
import { parseArgs } from 'node:util';

const types = new Map([
  ['feat', 'Add a feature'],
  ['fix', 'Fix a bug'],
  ['docs', 'Change documentation'],
  ['style', 'Change code formatting without changing behavior'],
  ['refactor', 'Restructure code without adding a feature or fixing a bug'],
  ['perf', 'Improve performance'],
  ['test', 'Add or update tests'],
  ['build', 'Change the build system or dependencies'],
  ['ci', 'Change CI configuration or scripts'],
  ['chore', 'Perform other maintenance'],
  ['revert', 'Revert a previous change'],
]);

const help = `Usage: node scripts/shared/check-commit-message.mjs [options] <message-file>
       node scripts/shared/check-commit-message.mjs [options] --message <text>

Checks a Conventional Commits subject: type[(scope)][!]: description
Write the subject on the first line. The scope is optional by default. A scope
uses lowercase ASCII letters and digits, optionally separated by hyphens, dots,
underscores, or slashes. Write one space after the colon. The description must
be nonempty, with no leading or trailing whitespace or control characters.
Unknown types and malformed scopes are disallowed.

Allowed types:
${Array.from(types, ([type, description]) => `  ${type.padEnd(9)} ${description}`).join('\n')}

Use revert: description or revert(scope): description for a revert, replacing
Git's generated subject if needed.

Place ! before the colon to mark a breaking change. An optional body and footer
may follow the subject, separated by blank lines. Use a BREAKING CHANGE: footer
to describe a breaking change. Body and footer content is accepted as written.

Options:
  --message <text>             Supply message text in place of a message file.
  --scope <scope>              Require a listed scope in either mode. May be repeated.
  --release-version <version>  Require release[(scope)]: <version> with an exact version.
  --help                       Show this rundown.

The release type is reserved for release mode. Pass the expected version as a
single token. The subject must match it exactly, without ! or additional text.
Release mode disallows ordinary types.

Examples:
  node scripts/shared/check-commit-message.mjs .git/COMMIT_EDITMSG
  node scripts/shared/check-commit-message.mjs --message 'fix: refresh tokens'
  node scripts/shared/check-commit-message.mjs --scope auth --message 'fix(auth): refresh tokens'
  node scripts/shared/check-commit-message.mjs --release-version 1.2.3 --message 'release: 1.2.3'
  node scripts/shared/check-commit-message.mjs --scope app --release-version 1.2.3 --message 'release(app): 1.2.3'`;

const scopePattern = /^[a-z0-9]+(?:[-._/][a-z0-9]+)*$/u;
const controlCharacter = /[\u0000-\u001f\u007f-\u009f\u2028\u2029]/u;

function validate(values, positionals) {
  const { message = [], scope = [], 'release-version': releaseVersion = [] } = values;
  if (message.length + positionals.length !== 1 || releaseVersion.length > 1) {
    throw new Error('Provide one message file or one --message, and at most one --release-version.');
  }

  if (scope.some(value => !scopePattern.test(value))) {
    throw new Error('Each --scope must be a valid lowercase scope.');
  }

  const [expectedVersion] = releaseVersion;
  if (expectedVersion !== undefined &&
    (expectedVersion.length === 0 || /\s/u.test(expectedVersion) || controlCharacter.test(expectedVersion))) {
    throw new Error('--release-version requires a version without whitespace or control characters.');
  }

  let content = message[0];
  if (content === undefined) {
    try {
      content = readFileSync(positionals[0], 'utf8');
    } catch {
      throw new Error('Could not read the commit message file.');
    }
  }

  const [subject] = content.split(/\r?\n/u, 1);
  const match = /^([a-z]+)(?:\(([^)]+)\))?(!)?: (.+)$/u.exec(subject);
  if (!match || controlCharacter.test(subject)) {
    throw new Error('Use type[(scope)][!]: description on the first line.');
  }

  const [, type, actualScope, breaking, description] = match;
  if (actualScope !== undefined && !scopePattern.test(actualScope)) {
    throw new Error('Use a valid lowercase scope in the subject.');
  }

  if (scope.length > 0 && !scope.includes(actualScope)) {
    throw new Error('Use a scope from the allowlist in the subject.');
  }

  if (description !== description.trim()) {
    throw new Error('Use a description without leading or trailing whitespace.');
  }

  if (expectedVersion !== undefined) {
    if (type !== 'release' || breaking || description !== expectedVersion) {
      throw new Error('Release mode requires release[(scope)]: followed by the exact expected version.');
    }
  } else if (!types.has(type)) {
    throw new Error('Use an allowed commit type. The release type requires --release-version.');
  }
}

function main() {
  let args;
  try {
    args = parseArgs({
      allowPositionals: true,
      options: {
        help: { type: 'boolean' },
        message: { type: 'string', multiple: true },
        scope: { type: 'string', multiple: true },
        'release-version': { type: 'string', multiple: true },
      },
    });
  } catch {
    throw new Error('Invalid arguments. Run with --help for usage.');
  }

  if (args.values.help) {
    console.log(help);
    return;
  }

  validate(args.values, args.positionals);
}

try {
  main();
} catch (error) {
  console.error(`check-commit-message: ${error.message}`);
  process.exitCode = 1;
}
