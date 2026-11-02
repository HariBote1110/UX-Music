// Minimal declarations for the Node APIs used by the offline fixture checker.
// The production contract and generated types do not depend on Node.
declare module 'node:fs' {
  function readFileSync(path: string, encoding: 'utf8'): string;
  const fs: { readFileSync: typeof readFileSync };
  export default fs;
}
declare module 'node:assert/strict' {
  const assert: {
    equal(actual: unknown, expected: unknown, message?: string): void;
    deepEqual(actual: unknown, expected: unknown, message?: string): void;
  };
  export default assert;
}
