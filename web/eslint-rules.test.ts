// The lint rule that keeps ship URLs in shipAddress.ts.
import { RuleTester } from 'eslint';
import { describe, it } from 'vitest';
// @ts-expect-error the rules file is plain JavaScript with no declarations.
import admiral from './eslint-rules.js';

RuleTester.describe = describe;
RuleTester.it = it;

const filename = 'src/app/Peek.tsx';
const errors = [{ message: /shipAddress\.ts/ }];

new RuleTester().run('no-hand-ship-url', admiral.rules['no-hand-ship-url'], {
  valid: [
    { filename: 'src/app/shipAddress.ts', code: 'const p = `/ships/${s}`;' },
    { filename: 'src/app/Peek.test.tsx', code: 'const p = `/ships/${s}`;' },
    { filename: 'src/app/router.test.ts', code: "const p = '/app/stations/b/ships/s';" },
    { filename, code: '// GET /api/v1/ships/<session> and /inbox/${s}\n/* `/bridge/${s}` */\nconst a = 1;' },
    { filename, code: 'const p = `${base}/worker-ships/stop`;' },
    { filename, code: "const p = '/inbox/viewed';" },
    { filename, code: "const p = '/app/inbox';" },
    { filename, code: 'const p = `/app/inbox${search}`;' },
  ],
  invalid: [
    { filename, code: 'const p = `/ships/${s}`;', errors },
    { filename, code: "const p = '/api/v1/ships/' + s;", errors },
    { filename, code: 'const p = `/inbox/${s}/${id}`;', errors },
    { filename, code: 'const p = `/ws/v1/bridge/${s}`;', errors },
    { filename, code: 'const p = `/app/chat/${f}/item/${s}`;', errors },
    { filename, code: 'const p = `/api/v1/stations/${id}`;', errors },
    { filename, code: "const p = '/inbox/' + s;", errors },
    { filename, code: "const p = base + '/item/' + s;", errors },
    { filename, code: 'const p = `ships/${s}`;', errors },
  ],
});
