// Test helper: loads the contract fixtures shared with the Go and Swift suites
// (api/fixtures at the repository root). Only imported from *.test.ts files.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

export function loadFixture<T = unknown>(name: string): T {
    const path = fileURLToPath(new URL(`../../../../../api/fixtures/${name}`, import.meta.url));
    return JSON.parse(readFileSync(path, 'utf8')) as T;
}
