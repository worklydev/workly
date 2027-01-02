import { createIO, runAction } from './lib.mjs';

try {
  await runAction();
} catch (err) {
  const io = createIO();
  io.error(err instanceof Error ? err.message : String(err));
  process.exitCode = 1;
}
