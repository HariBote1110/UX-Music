// Test helper: loads the contract fixtures shared with the Go and Swift suites
// (api/fixtures at the repository root). Only imported from *.test.ts files.
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const fixtureDirectory = resolve(dirname(fileURLToPath(import.meta.url)), '../../../../../api/fixtures');

export function loadFixture<T = unknown>(name: string): T {
    return JSON.parse(readFileSync(resolve(fixtureDirectory, name), 'utf8')) as T;
}
