// Helper for test-upgrade.sh: database snapshots, comparisons, one-time codes and a
// stand-in push relay. Needs only Node 24.
import { createHmac, generateKeyPairSync, randomBytes } from 'node:crypto';
import { appendFileSync, copyFileSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { createServer as createSocket } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

// Changes an upgrade is expected to make. Anything not named here fails the run, so
// add to these lists when a new release changes old data or old responses on purpose.
//
// Stored data: the only expected change to existing rows is one new schema_migrations
// row for each new migration (checked in compareData).
//
// API responses: fields that are new, each with the value an upgraded server must give.
const apiAdditions = [
	{ path: /(^|\.)(devices\.\d+|device)\.encrypted$/, value: false },
	{ path: /(^|\.)(devices\.\d+|device)\.push$/, value: 'no_key' },
	{ path: /^server\.push_relay$/, value: { configured: false, status: '', used_this_month: 0, monthly_cap: null } },
];
// Fields that depend on the clock or the server address rather than on stored data.
const apiVolatile = /(^|\.)(failed_cutoff|last_seen_at|public_url)$/;
// The server's own version, which must become the new one.
const apiVersion = /^(server\.version|version)$/;
const apiVersionFiles = new Set(['system', 'device-me']);

const fail = (message) => {
	console.log(message);
	process.exit(1);
};
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

// --- Snapshots ---

async function snapshot(dataDir, out) {
	const { DatabaseSync } = await import('node:sqlite');
	// Work on a copy, so that reading can never change the tested database.
	const copy = mkdtempSync(join(tmpdir(), 'tickify-snapshot-'));
	try {
		for (const name of readdirSync(dataDir)) {
			if (name.startsWith('tickify.db')) copyFileSync(join(dataDir, name), join(copy, name));
		}
		if (!existsSync(join(copy, 'tickify.db'))) fail(`no tickify.db in ${dataDir}`);
		const db = new DatabaseSync(join(copy, 'tickify.db'));
		const all = (sql, ...args) => db.prepare(sql).all(...args).map((row) => ({ ...row }));
		const id = (name) => `"${name.replaceAll('"', '""')}"`;
		const result = {
			userVersion: all('PRAGMA user_version')[0].user_version,
			integrity: all('PRAGMA integrity_check').map((row) => row.integrity_check),
			foreignKeys: all('PRAGMA foreign_key_check'),
			schema: all('SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name'),
			tables: {},
		};
		for (const { name } of all("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")) {
			const columns = all(`PRAGMA table_xinfo(${id(name)})`);
			const names = columns.map((column) => column.name);
			// quote() keeps the stored type: 5, 5.0, '5' and NULL all stay different.
			const select = names.map((column) => `quote(${id(column)}) AS ${id(column)}`).join(', ');
			result.tables[name] = {
				columns,
				primaryKey: columns.filter((column) => column.pk).sort((a, b) => a.pk - b.pk).map((column) => column.name),
				indexes: all(`PRAGMA index_list(${id(name)})`)
					.map((index) => ({ name: index.name, unique: index.unique, partial: index.partial, origin: index.origin, columns: all(`PRAGMA index_xinfo(${id(index.name)})`) }))
					.sort((a, b) => a.name.localeCompare(b.name)),
				foreignKeys: all(`PRAGMA foreign_key_list(${id(name)})`),
				rows: all(`SELECT ${select} FROM ${id(name)}`).sort((a, b) => JSON.stringify(a).localeCompare(JSON.stringify(b))),
			};
		}
		db.close();
		writeFileSync(out, JSON.stringify(result));
	} finally {
		rmSync(copy, { recursive: true, force: true });
	}
}

const load = (path) => JSON.parse(readFileSync(path, 'utf8'));

function integrity(path) {
	const snap = load(path);
	if (!same(snap.integrity, ['ok'])) fail(`PRAGMA integrity_check: ${snap.integrity.slice(0, 5).join('; ')}`);
	if (snap.foreignKeys.length) fail(`PRAGMA foreign_key_check: ${JSON.stringify(snap.foreignKeys.slice(0, 5))}`);
}

function versionCheck(path, migrationFiles) {
	const snap = load(path);
	const want = migrationFiles.map((file) => ({ version: String(Number(file.split('_')[0])), name: `'${file.replace(/^\d+_/, '').replace(/\.sql$/, '')}'` }));
	const latest = Number(want.at(-1).version);
	if (snap.userVersion !== latest) fail(`schema version is ${snap.userVersion}, expected ${latest}`);
	const got = (snap.tables.schema_migrations?.rows ?? [])
		.map((row) => ({ version: row.version, name: row.name }))
		.sort((a, b) => a.version - b.version);
	if (!same(got, want)) fail(`schema_migrations lists ${JSON.stringify(got)}, expected ${JSON.stringify(want)}`);
}

// compareSchema: the upgraded database must be what a new install would have.
function compareSchema(upgradedPath, freshPath) {
	const upgraded = load(upgradedPath);
	const fresh = load(freshPath);
	const problems = [];
	const objects = (snap) => new Map(snap.schema.map((object) => [`${object.type} ${object.name}`, object]));
	const have = objects(upgraded);
	const want = objects(fresh);
	for (const key of new Set([...have.keys(), ...want.keys()])) {
		if (!have.has(key)) problems.push(`${key}: missing after the upgrade`);
		else if (!want.has(key)) problems.push(`${key}: only in the upgraded database`);
		else if (!same(have.get(key), want.get(key))) problems.push(`${key}: definition differs\n    upgraded: ${have.get(key).sql}\n    fresh:    ${want.get(key).sql}`);
	}
	for (const [name, table] of Object.entries(fresh.tables)) {
		const other = upgraded.tables[name];
		if (!other) continue;
		for (const part of ['columns', 'indexes', 'foreignKeys']) {
			if (!same(other[part], table[part])) problems.push(`table ${name}: ${part} differ`);
		}
	}
	if (upgraded.userVersion !== fresh.userVersion) problems.push(`schema version ${upgraded.userVersion}, a new install has ${fresh.userVersion}`);
	if (problems.length) fail(problems.join('\n'));
}

// compareData: every old row and every old column value must survive unchanged.
function compareData(oldPath, newPath, freshPath, newFiles) {
	const before = load(oldPath);
	const after = load(newPath);
	const fresh = load(freshPath);
	const added = new Set(newFiles.map((file) => String(Number(file.split('_')[0]))));
	const problems = [];
	const notes = [];
	for (const [name, table] of Object.entries(before.tables)) {
		const next = after.tables[name];
		if (!next) {
			problems.push(`table ${name}: gone (${table.rows.length} rows)`);
			continue;
		}
		const columns = table.columns.map((column) => column.name);
		const present = new Set(next.columns.map((column) => column.name));
		const lost = columns.filter((column) => !present.has(column));
		if (lost.length) problems.push(`table ${name}: columns gone: ${lost.join(', ')}`);
		const kept = columns.filter((column) => present.has(column));
		const pick = (row) => Object.fromEntries(kept.map((column) => [column, row[column]]));
		let rows = next.rows.map(pick);
		if (name === 'schema_migrations') rows = rows.filter((row) => !added.has(row.version));
		if (rows.length !== table.rows.length) problems.push(`table ${name}: ${table.rows.length} rows before, ${rows.length} after`);
		const key = table.primaryKey.filter((column) => present.has(column));
		if (!key.length) {
			const sorted = (list) => list.map((row) => JSON.stringify(row)).sort();
			if (!same(sorted(table.rows.map(pick)), sorted(rows))) problems.push(`table ${name}: stored values changed`);
			continue;
		}
		const index = new Map(rows.map((row) => [JSON.stringify(key.map((column) => row[column])), row]));
		const changed = new Map();
		let missing = 0;
		for (const row of table.rows.map(pick)) {
			const match = index.get(JSON.stringify(key.map((column) => row[column])));
			if (!match) missing++;
			else for (const column of kept) if (match[column] !== row[column]) changed.set(column, (changed.get(column) ?? 0) + 1);
		}
		if (missing) problems.push(`table ${name}: ${missing} of ${table.rows.length} old rows are missing`);
		for (const [column, count] of changed) problems.push(`table ${name}: column ${column} changed in ${count} rows`);
		const fresher = next.columns.map((column) => column.name).filter((column) => !columns.includes(column));
		if (fresher.length) notes.push(`new columns in ${name}: ${fresher.join(', ')}`);
	}
	// Rows that a new migration puts in a new table must be there after an upgrade too.
	for (const [name, table] of Object.entries(after.tables)) {
		if (before.tables[name]) continue;
		notes.push(`new table ${name} (${table.rows.length} rows)`);
		if (!same(table.rows, fresh.tables[name]?.rows)) problems.push(`new table ${name}: its rows differ from a new install`);
	}
	if (problems.length) fail(problems.join('\n'));
	const total = Object.values(before.tables).reduce((sum, table) => sum + table.rows.length, 0);
	console.log(`${total} rows in ${Object.keys(before.tables).length} tables are unchanged`);
	for (const note of notes) console.log(note);
}

function identical(aPath, bPath) {
	const a = load(aPath);
	const b = load(bPath);
	if (!same(a.schema, b.schema) || a.userVersion !== b.userVersion) fail('the schema changed');
	const changed = Object.keys({ ...a.tables, ...b.tables }).filter((name) => !same(a.tables[name]?.rows, b.tables[name]?.rows));
	if (changed.length) fail(`rows changed in: ${changed.join(', ')}`);
}

// coverage: the old release must really hold each kind of data and state.
function coverage(path) {
	const { tables } = load(path);
	const values = (table, column) => new Set((tables[table]?.rows ?? []).map((row) => row[column]));
	const need = [
		['ticks', 'type', ["'notification'", "'decision'", "'progress'"]],
		['decisions', 'status', ["'awaiting_decision'", "'chosen'", "'timed_out'", "'cancelled'"]],
		['decisions', 'await_mode', ['0', '1']],
		['progress_ticks', 'status', ["'ongoing'", "'completed'", "'failed'"]],
		['progress_ticks', 'progress_type', ["'raw'", "'percentage'"]],
		['progress_ticks', 'acknowledged', ['0', '1']],
		['connected_devices', 'platform', ["'ios'", "'android'"]],
	];
	const missing = [];
	for (const [table, column, wanted] of need) {
		const found = values(table, column);
		for (const value of wanted) if (!found.has(value)) missing.push(`no ${table} row with ${column} = ${value}`);
	}
	if (tables.ticks && !tables.ticks.rows.some((row) => row.history_hidden_revision !== 'NULL')) missing.push('no hidden History tick');
	if (tables.progress_ticks && !tables.progress_ticks.rows.some((row) => row.parent_tick_id !== 'NULL')) missing.push('no child Progress step');
	if (tables.admin_account && tables.admin_account.rows[0].totp_secret === "''") missing.push('two-factor authentication is not on');
	if (missing.length) fail(missing.join('\n'));
	const empty = Object.keys(tables).filter((name) => !tables[name].rows.length);
	const total = Object.values(tables).reduce((sum, table) => sum + table.rows.length, 0);
	console.log(`${total} rows in ${Object.keys(tables).length} tables`);
	if (empty.length) console.log(`Warning: no data in ${empty.join(', ')}. Extend the fill step to cover it.`);
}

// --- API responses ---

// compareApi checks the recorded responses of two directories. With --exact, the two
// servers are the same release and no additions are allowed.
function compareApi(oldDir, newDir, newVersion, exact) {
	const problems = [];
	const seen = new Set();
	const walk = (name, path, a, b) => {
		if (apiVolatile.test(path)) return;
		// A response schema link holds the server address: compare the rest of it.
		if (path === '$schema' && a && b) [a, b] = [new URL(a).pathname, new URL(b).pathname];
		if (!exact && apiVersionFiles.has(name) && apiVersion.test(path)) {
			if (b !== newVersion) problems.push(`${name}: ${path} is ${JSON.stringify(b)}, expected ${newVersion}`);
			return;
		}
		if (a && b && typeof a === 'object' && typeof b === 'object' && Array.isArray(a) === Array.isArray(b)) {
			for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
				const next = path ? `${path}.${key}` : key;
				if (!(key in b)) problems.push(`${name}: ${next} is gone`);
				else if (!(key in a)) {
					const rule = !exact && apiAdditions.find((addition) => addition.path.test(next));
					if (rule && same(rule.value, b[key])) seen.add(next.replace(/\.\d+\./g, '[].'));
					else problems.push(`${name}: unexpected new field ${next} = ${JSON.stringify(b[key])}`);
				} else walk(name, next, a[key], b[key]);
			}
			return;
		}
		if (a !== b) problems.push(`${name}: ${path || 'response'} changed`);
	};
	const names = readdirSync(oldDir).sort();
	for (const name of names) {
		const a = readFileSync(join(oldDir, name));
		if (!existsSync(join(newDir, name))) {
			problems.push(`${name}: not recorded`);
			continue;
		}
		const b = readFileSync(join(newDir, name));
		let parsed;
		try {
			parsed = [JSON.parse(a), JSON.parse(b)];
		} catch {
			if (!a.equals(b)) problems.push(`${name}: content changed`);
			continue;
		}
		walk(name, '', ...parsed);
	}
	if (problems.length) fail(problems.slice(0, 20).join('\n'));
	console.log(`${names.length} responses match`);
	if (seen.size) console.log(`named additions: ${[...seen].sort().join(', ')}`);
}

// --- Small tools ---

function totp(secret, step) {
	const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
	let bits = '';
	for (const char of secret.replace(/=+$/, '')) bits += alphabet.indexOf(char).toString(2).padStart(5, '0');
	const key = Buffer.from(bits.match(/.{8}/g).map((byte) => parseInt(byte, 2)));
	const counter = Buffer.alloc(8);
	counter.writeBigUInt64BE(BigInt(step));
	const mac = createHmac('sha1', key).update(counter).digest();
	const offset = mac[mac.length - 1] & 15;
	return String((mac.readUInt32BE(offset) & 0x7fffffff) % 1000000).padStart(6, '0');
}

const freePort = () =>
	new Promise((resolve) => {
		const socket = createSocket().listen(0, '127.0.0.1', () => {
			const { port } = socket.address();
			socket.close(() => resolve(port));
		});
	});

// relay stands in for a push relay on 127.0.0.1 and logs how many targets it was sent.
function relay(port, log) {
	createServer((request, response) => {
		let body = '';
		request.on('data', (chunk) => (body += chunk));
		request.on('end', () => {
			response.setHeader('content-type', 'application/json');
			if (request.url === '/v1/ping') {
				appendFileSync(log, 'ping\n');
				response.end(JSON.stringify({ ok: true, key: { id: 'k1', name: 'upgrade-test' }, platforms: ['ios', 'android'] }));
				return;
			}
			const { targets } = JSON.parse(body);
			for (const target of targets) appendFileSync(log, `push ${target.sealed ? 'sealed' : 'plain'}\n`);
			response.end(JSON.stringify({ results: targets.map(() => ({ status: 'sent' })) }));
		});
	}).listen(Number(port), '127.0.0.1');
}

// jsonValue prints one value, addressed by a dotted path, from a JSON file.
function jsonValue(path, key) {
	let value = load(path);
	for (const part of key.split('.')) value = value?.[part];
	if (value === undefined || value === null) process.exit(1);
	console.log(typeof value === 'object' ? JSON.stringify(value) : String(value));
}

const [command, ...args] = process.argv.slice(2);
const list = (value) => value.split(/\s+/).filter(Boolean);
switch (command) {
	case 'snapshot': await snapshot(...args); break;
	case 'integrity': integrity(...args); break;
	case 'version': versionCheck(args[0], list(args[1])); break;
	case 'schema': compareSchema(...args); break;
	case 'data': compareData(args[0], args[1], args[2], list(args[3])); break;
	case 'identical': identical(...args); break;
	case 'coverage': coverage(...args); break;
	case 'api': compareApi(args[0], args[1], args[2], args[3] === '--exact'); break;
	case 'json': jsonValue(...args); break;
	case 'totp': console.log(totp(...args)); break;
	case 'secret': console.log(randomBytes(24).toString('hex')); break;
	case 'port': console.log(await freePort()); break;
	case 'x25519': console.log(generateKeyPairSync('x25519').publicKey.export({ format: 'jwk' }).x); break;
	case 'relay': relay(...args); break;
	default: fail(`unknown command: ${command}`);
}
