function deepEqual(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== "object" || typeof b !== "object" || a === null || b === null) {
    return false;
  }
  if (a instanceof Uint8Array && b instanceof Uint8Array) {
    if (a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
      if (a[i] !== b[i]) return false;
    }
    return true;
  }
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
      if (!deepEqual(a[i], b[i])) return false;
    }
    return true;
  }
  const aRec = a as Record<string, unknown>;
  const bRec = b as Record<string, unknown>;
  const aKeys = Object.keys(aRec);
  const bKeys = Object.keys(bRec);
  if (aKeys.length !== bKeys.length) return false;
  for (const key of aKeys) {
    if (!(key in bRec) || !deepEqual(aRec[key], bRec[key])) return false;
  }
  return true;
}

export function assertEquals<T>(actual: T, expected: T, message?: string): void {
  if (!deepEqual(actual, expected)) {
    const detail = message ? `${message}: ` : "";
    throw new Error(
      `${detail}expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`,
    );
  }
}

export function assertContains(haystack: string, needle: string, message?: string): void {
  if (!haystack.includes(needle)) {
    const detail = message ? `${message}: ` : "";
    throw new Error(`${detail}expected ${JSON.stringify(haystack)} to contain ${JSON.stringify(needle)}`);
  }
}

export function assertNotContains(haystack: string, needle: string, message?: string): void {
  if (haystack.includes(needle)) {
    const detail = message ? `${message}: ` : "";
    throw new Error(
      `${detail}expected ${JSON.stringify(haystack)} not to contain ${JSON.stringify(needle)}`,
    );
  }
}

export async function assertRejects<E extends Error>(
  fn: () => Promise<unknown>,
  errorClass: new (...args: never[]) => E,
  msgIncludes?: string,
): Promise<E> {
  let caught: unknown;
  let threw = false;
  try {
    await fn();
  } catch (err) {
    caught = err;
    threw = true;
  }
  if (!threw) {
    throw new Error(`expected function to reject with ${errorClass.name}, but it resolved`);
  }
  if (!(caught instanceof errorClass)) {
    const actual = caught instanceof Error ? caught.constructor.name : typeof caught;
    throw new Error(`expected rejection of type ${errorClass.name}, got ${actual}`);
  }
  if (msgIncludes !== undefined && !caught.message.includes(msgIncludes)) {
    throw new Error(
      `expected error message "${caught.message}" to include "${msgIncludes}"`,
    );
  }
  return caught;
}

export function assertThrows(fn: () => unknown, includes: string): void {
  try {
    fn();
  } catch (err) {
    assertContains(err instanceof Error ? err.message : String(err), includes);
    return;
  }
  throw new Error(`nothing was thrown; wanted ${JSON.stringify(includes)}`);
}
