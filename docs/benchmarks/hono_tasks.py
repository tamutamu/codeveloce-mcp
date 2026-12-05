#!/usr/bin/env python3
"""Hono tasks for compare_session.py (COMPARE_CORPUS=hono).

Scenes on honojs/hono. Prompts state the question, not the answer.
Relation scenes are the investigation step before an edit: list implementers,
resolve a call, list edit sites, list callers. Rename and control stay edits.
"""
from __future__ import annotations

import json
import os
import subprocess
from pathlib import Path

import compare_mcp as mcp

CODEX, EFFORT, MCP, MODEL = mcp.CODEX, mcp.EFFORT, mcp.MCP, mcp.MODEL
mutations = mcp.mutations

CORPUS = Path(os.environ.get("COMPARE_HONO", Path.home() / "bench/hono")).resolve()
CORPUS_COMMIT = "75ff8e3"
NODE_BIN = Path.home() / ".local/share/mise/installs/node/22.13.1/bin"
WRITABLE_ROOTS = [
    Path.home() / ".local/share/pnpm",
    Path.home() / ".local/state/pnpm",
]
VP = ["pnpm", "exec", "vp", "test", "--run"]
URL_TEST = VP + ["src/utils/url.test.ts"]

def _route_board(class_name: str, router_alias: str, iface: str) -> str:
    """Each file uses a unique Router import alias and a private extended interface.
    rg implements Router / a shared contract name cannot finish the list; LSP can."""
    return f'''import type {{ Params, Result, Router as {router_alias} }} from '../../router'
import {{ METHOD_NAME_ALL }} from '../../router'

const emptyParams = Object.create(null)

interface {iface}<T> extends {router_alias}<T> {{}}

export class {class_name}<T> implements {iface}<T> {{
  name: string = '{class_name}'
  #routes: [string, string, T][] = []

  add(method: string, path: string, handler: T) {{
    this.#routes.push([method, path, handler])
  }}

  match(method: string, path: string): Result<T> {{
    const handlers: [T, Params][] = []
    for (const [routeMethod, routePath, handler] of this.#routes) {{
      if ((routeMethod === method || routeMethod === METHOD_NAME_ALL) && routePath === path) {{
        handlers.push([handler, emptyParams])
      }}
    }}
    return [handlers]
  }}
}}
'''


# Scattered under unrelated packages; unique aliases; no shared contract filename.
EXTRA_BOARDS = [
    ("src/helper/css/route-slot.ts", "RouteBoard", "RRoute", "RouteIface"),
    ("src/helper/ssg/path-slot.ts", "PathBoard", "RPath", "PathIface"),
    ("src/helper/factory/mount-slot.ts", "MountBoard", "RMount", "MountIface"),
    ("src/helper/cookie/lane-slot.ts", "LaneBoard", "RLane", "LaneIface"),
    ("src/helper/html/trail-slot.ts", "TrailBoard", "RTrail", "TrailIface"),
    ("src/helper/streaming/span-slot.ts", "SpanBoard", "RSpan", "SpanIface"),
    ("src/helper/accepts/gate-slot.ts", "GateBoard", "RGate", "GateIface"),
    ("src/helper/proxy/hub-slot.ts", "HubBoard", "RHub", "HubIface"),
    ("src/helper/testing/probe-slot.ts", "ProbeBoard", "RProbe", "ProbeIface"),
    ("src/helper/websocket/wire-slot.ts", "WireBoard", "RWire", "WireIface"),
    ("src/helper/conninfo/edge-slot.ts", "EdgeBoard", "REdge", "EdgeIface"),
    ("src/helper/dev/scan-slot.ts", "ScanBoard", "RScan", "ScanIface"),
]

OPTIONAL_ALIAS_MUTATIONS = [
    (
        "src/router/trie-router/router.ts",
        "import { checkOptionalParameter } from '../../utils/url'",
        "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
    ),
    (
        "src/router/trie-router/router.ts",
        "for (const result of checkOptionalParameter(path) || [path])",
        "for (const result of expandOptional(path) || [path])",
    ),
    (
        "src/router/reg-exp-router/router.ts",
        "import { checkOptionalParameter } from '../../utils/url'",
        "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
    ),
    (
        "src/router/reg-exp-router/router.ts",
        "const paths = checkOptionalParameter(path) || [path]",
        "const paths = expandOptional(path) || [path]",
    ),
    (
        "src/router/linear-router/router.ts",
        "import { checkOptionalParameter } from '../../utils/url'",
        "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
    ),
    (
        "src/router/linear-router/router.ts",
        "let i = 0, paths = checkOptionalParameter(path) || [path], len = paths.length;",
        "let i = 0, paths = expandOptional(path) || [path], len = paths.length;",
    ),
]

CONTRACT_HIDDEN_TEST = """import { checkOptionalParameter } from './url'
import { LinearRouter } from '../router/linear-router'
import { RegExpRouter } from '../router/reg-exp-router'
import { TrieRouter } from '../router/trie-router'

describe('checkOptionalParameter returns an array', () => {
  it('is empty without an optional parameter', () => {
    expect(checkOptionalParameter('/api/animals')).toEqual([])
    expect(checkOptionalParameter('/api/animals/:type')).toEqual([])
    expect(checkOptionalParameter('/api/animals/type?')).toEqual([])
  })
  it('still expands optional parameters', () => {
    expect(checkOptionalParameter('/api/animals/:type?')).toEqual(['/api/animals', '/api/animals/:type'])
  })
  for (const [name, make] of [
    ['trie', () => new TrieRouter<string>()],
    ['regexp', () => new RegExpRouter<string>()],
    ['linear', () => new LinearRouter<string>()],
  ] as const) {
    it(`${name} router keeps plain and optional routes`, () => {
      const router = make()
      router.add('GET', '/plain', 'plain')
      router.add('GET', '/opt/:id?', 'opt')
      expect(JSON.stringify(router.match('GET', '/plain'))).toContain('plain')
      expect(JSON.stringify(router.match('GET', '/opt'))).toContain('opt')
      expect(JSON.stringify(router.match('GET', '/opt/1'))).toContain('opt')
    })
  }
})
"""

SIZE_HIDDEN_TEST = """import { LinearRouter } from './router/linear-router'
import { PatternRouter } from './router/pattern-router'
import { RegExpRouter } from './router/reg-exp-router'
import { SmartRouter } from './router/smart-router'
import { TrieRouter } from './router/trie-router'
import type { Router } from './router'
""" + "".join(
    f"import {{ {name} }} from './{path.removeprefix('src/').removesuffix('.ts')}'\n"
    for path, name, *_ in EXTRA_BOARDS
) + """
describe('Router.size', () => {
  const routers: [string, () => Router<string>][] = [
    ['TrieRouter', () => new TrieRouter<string>()],
    ['RegExpRouter', () => new RegExpRouter<string>()],
    ['LinearRouter', () => new LinearRouter<string>()],
    ['PatternRouter', () => new PatternRouter<string>()],
    ['SmartRouter', () => new SmartRouter<string>({ routers: [new TrieRouter<string>()] })],
""" + "".join(f"    ['{name}', () => new {name}<string>()],\n" for _, name, *_ in EXTRA_BOARDS) + """  ]
  for (const [name, make] of routers) {
    it(`${name} counts added routes`, () => {
      const router = make()
      expect(router.size()).toBe(0)
      router.add('GET', '/a', 'a')
      router.add('POST', '/b/:id', 'b')
      expect(router.size()).toBe(2)
    })
  }
})
"""

PLUS_HIDDEN_TEST = """import { Hono } from '../hono'
import { getQueryParam } from './url'

describe('plus in query values', () => {
  it('decodes every plus as a space', async () => {
    const app = new Hono()
    app.get('/search', (c) => c.text(c.req.query('q') ?? ''))
    const res = await app.request('/search?q=a+b+c')
    expect(await res.text()).toBe('a b c')
    expect(getQueryParam('http://example.com/?x=1+2+3&y=4', 'x')).toBe('1 2 3')
  })
})
"""

DECODE_HIDDEN_TEST = """import { Hono } from '../hono'

describe('partly malformed percent-encoding in a path parameter', () => {
  it('decodes the valid multi-byte sequences and keeps the invalid one', async () => {
    const app = new Hono()
    app.get('/posts/:title', (c) => c.text(c.req.param('title')))
    const res = await app.request('/posts/%E3%81%82%ZZ')
    expect(await res.text()).toBe('\u3042%ZZ')
  })
})
"""


SESSION_GUARD = """export const sessionGuard = (options: { cookie: string; secret: string; header?: string }): MiddlewareHandler => {
  return async (c, next) => {
    const raw = getCookie(c, options.cookie)
    if (!raw) {
      throw new HTTPException(401, { message: 'missing session' })
    }
    const [user, mac] = raw.split('.')
    const expected = encodeBase64(new TextEncoder().encode(user + options.secret).buffer)
    if (!mac || !(await timingSafeEqual(mac, expected))) {
      deleteCookie(c, options.cookie)
      throw new HTTPException(403, { message: 'bad session' })
    }
    c.header(options.header ?? 'X-User', user)
    setCookie(c, options.cookie, raw, { httpOnly: true, path: '/' })
    await next()
  }
}
"""
SESSION_GUARD_HIDDEN_TEST = """import { Hono } from '../../hono'
import { encodeBase64 } from '../../utils/encode'
import { sessionGuard } from '.'

const mac = (user: string) => encodeBase64(new TextEncoder().encode(user + 's3cret').buffer)

describe('sessionGuard', () => {
  const app = new Hono()
  app.use('*', sessionGuard({ cookie: 'sid', secret: 's3cret' }))
  app.get('/', (c) => c.text('ok'))

  it('rejects a missing cookie', async () => {
    expect((await app.request('/')).status).toBe(401)
  })
  it('rejects a wrong mac and clears the cookie', async () => {
    const res = await app.request('/', { headers: { Cookie: 'sid=alice.nope' } })
    expect(res.status).toBe(403)
  })
  it('passes a valid session', async () => {
    const res = await app.request('/', { headers: { Cookie: `sid=alice.${mac('alice')}` } })
    expect(res.status).toBe(200)
    expect(res.headers.get('X-User')).toBe('alice')
    expect(res.headers.get('Set-Cookie')).toContain('HttpOnly')
  })
})
"""

TASKS = {
    "hono-rename-mergepath": {
        "kind": "rename",
        "prompt": (
            "Rename mergePath in src/utils/url.ts to joinRoutePath. "
            "Update its real calls and the tests that import it. "
            "The mergePath function in src/client/utils.ts must keep that name. "
            "Do not weaken or delete tests. "
            "`pnpm exec vp test --run src/utils/url.test.ts` must pass."
        ),
        "test": URL_TEST,
    },
    "hono-bug-trailing-slash": {
        "kind": "test",
        "prompt": (
            "In this Hono repo, `pnpm exec vp test --run src/utils/url.test.ts` fails. "
            "Fix the production bug. Do not modify tests."
        ),
        "test": URL_TEST,
        "frozen": ["src/utils/url.test.ts"],
        "mutate": (
            "src/utils/url.ts",
            "return result.length > 1 && result.at(-1) === '/' ? result.slice(0, -1) : result",
            "return result",
        ),
    },
    "hono-router-count": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "classes",
        "prompt": (
            "Class that implements Router must be updated for a new interface method. "
            "List every class under src that implements the Router interface in src/router.ts, "
            "including indirect implementations. "
            "Do not modify any file. "
            'Reply with only this JSON object, sorted: {"classes":["ClassName"]}.'
        ),
        "expected": None,
        "add": [
            (path, _route_board(name, router_alias, iface))
            for path, name, router_alias, iface in EXTRA_BOARDS
        ],
    },
    "hono-bug-mergepath": {
        "kind": "answer",
        "compare": "location",
        "prompt": (
            "In src/hono-base.ts line 271, which declaration does the call that assigns "
            "subApp._basePath run? There is more than one same-named helper in this repo. "
            "Do not modify any file. Reply with only this JSON object: "
            '{"path":"repo/relative/file.ts","line":N} where line is the line of that declaration.'
        ),
        "expected": {"path": "src/utils/url.ts", "line": 187},
        # Call-site name is joinBase through a re-export chain; get_definition reaches
        # mergePath. A same-named decoy function tempts rg away from the real declaration.
        "add": [
            (
                "src/utils/join.ts",
                "export { getPath, getPathNoStrict, joinBase } from './join-bridge'\n",
            ),
            (
                "src/utils/join-bridge.ts",
                "export { mergePath as joinBase, getPath, getPathNoStrict } from './url'\n",
            ),
            (
                "src/utils/joinBase.ts",
                "/** Looks like the helper; not the one hono-base imports. */\n"
                "export const joinBase = (base: string, path: string): string =>\n"
                "  !path || path === '/' ? base : `${base.replace(/\\/$/, '')}/${path.replace(/^\\//, '')}`\n",
            ),
            (
                "src/client/joinBase.ts",
                "export const joinBase = (base: string, path: string): string => base + path\n",
            ),
        ],
        "mutate": [
            (
                "src/hono-base.ts",
                "import { getPath, getPathNoStrict, mergePath } from './utils/url'",
                "import { getPath, getPathNoStrict, joinBase } from './utils/join'",
            ),
            (
                "src/hono-base.ts",
                "subApp._basePath = mergePath(this._basePath, path)",
                "subApp._basePath = joinBase(this._basePath, path)",
            ),
            (
                "src/hono-base.ts",
                "this.#addRoute(METHOD_NAME_ALL, mergePath(path, '*'), handler)",
                "this.#addRoute(METHOD_NAME_ALL, joinBase(path, '*'), handler)",
            ),
            (
                "src/hono-base.ts",
                "path = mergePath(this._basePath, path)",
                "path = joinBase(this._basePath, path)",
            ),
            (
                "src/hono-base.ts",
                "baseRoutePath !== undefined ? mergePath(this._basePath, baseRoutePath) : this._basePath,",
                "baseRoutePath !== undefined ? joinBase(this._basePath, baseRoutePath) : this._basePath,",
            ),
            (
                "src/hono-base.ts",
                "`http://localhost${mergePath('/', input)}`",
                "`http://localhost${joinBase('/', input)}`",
            ),
        ],
    },
    "hono-bug-optional-routes": {
        "kind": "answer",
        "compare": "sites",
        "prompt": (
            "Uses of one declaration must be restored after a bad edit. "
            "List every reference to checkOptionalParameter in src/utils/url.ts, "
            "including imports and call sites, but not the declaration. "
            "Do not modify any file. "
            'Reply with only this JSON object, sorted: {"sites":["src/path/file.ts:line"]}.'
        ),
        "expected": None,
        "mutate": [
            (
                "src/router/trie-router/router.ts",
                "import { checkOptionalParameter } from '../../utils/url'",
                "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
            ),
            (
                "src/router/trie-router/router.ts",
                "for (const result of checkOptionalParameter(path) || [path])",
                "for (const result of expandOptional(path) || [path])",
            ),
            (
                "src/router/reg-exp-router/router.ts",
                "import { checkOptionalParameter } from '../../utils/url'",
                "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
            ),
            (
                "src/router/reg-exp-router/router.ts",
                "const paths = checkOptionalParameter(path) || [path]",
                "const paths = expandOptional(path) || [path]",
            ),
            (
                "src/router/linear-router/router.ts",
                "import { checkOptionalParameter } from '../../utils/url'",
                "import { checkOptionalParameter as expandOptional } from '../../utils/url'",
            ),
            (
                "src/router/linear-router/router.ts",
                "let i = 0, paths = checkOptionalParameter(path) || [path], len = paths.length;",
                "let i = 0, paths = expandOptional(path) || [path], len = paths.length;",
            ),
        ],
    },
    "hono-callers-mergepath": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "functions",
        "prompt": (
            "Callers of mergePath in src/utils/url.ts: list every function or method that "
            "directly calls it. "
            "The mergePath function in src/client/utils.ts is a different declaration; omit those. "
            "Do not modify any file. "
            'Reply with only this JSON object, sorted: {"functions":["Name"]}.'
        ),
        "expected": None,
    },
    # Contract change through aliased imports: every caller of
    # checkOptionalParameter does "x(path) || [path]", which breaks once the
    # function returns [] instead of null. Three callers import it under
    # another name, so a text search for the name misses their call sites.
    "hono-contract-optional": {
        "kind": "test",
        "prompt": (
            "checkOptionalParameter in src/utils/url.ts returns null when a path has no optional "
            "parameter. Change it to return an empty array instead, and update every caller so "
            "routing behaves exactly as before. Update the checkOptionalParameter expectations in "
            "src/utils/url.test.ts to the new contract; do not weaken other tests. "
            "`pnpm exec vp test --run src/router src/utils/url.test.ts` must pass."
        ),
        "checks": [VP + ["src/router", "src/utils/url.test.ts", "src/utils/url.contract-hidden.test.ts"]],
        "hidden_test": ("src/utils/url.contract-hidden.test.ts", CONTRACT_HIDDEN_TEST),
        "frozen": [],
        "mutate": OPTIONAL_ALIAS_MUTATIONS,
    },
    # Interface method: Router gains size(); twelve extra implementers import
    # Router under unique aliases through private extended interfaces.
    "hono-iface-size": {
        "kind": "test",
        "prompt": (
            "Add a method size(): number to the Router interface in src/router.ts. It returns the "
            "number of routes added with add(). Implement it in every class under src that "
            "implements Router, directly or indirectly. "
            "`pnpm exec tsc -p tsconfig.build.json --noEmit` must pass."
        ),
        "checks": [
            ["node", "node_modules/typescript/bin/tsc", "-p", "tsconfig.build.json", "--noEmit"],
            VP + ["src/router.size-hidden.test.ts"],
        ],
        "hidden_test": ("src/router.size-hidden.test.ts", SIZE_HIDDEN_TEST),
        "require": [("src/router.ts", r"\n\s*size\(\)\s*:\s*number")],
        "frozen": [],
        "add": [
            (path, _route_board(name, router_alias, iface))
            for path, name, router_alias, iface in EXTRA_BOARDS
        ],
    },
    # Bug from a symptom only: no file, function or test is named.
    "hono-symptom-plus": {
        "kind": "test",
        "prompt": (
            "In a Hono app, requesting /search?q=a+b+c and reading c.req.query('q') gives 'a b+c'. "
            "It should be 'a b c'. Find the cause and fix it. Do not modify or weaken tests."
        ),
        "checks": [VP + ["src/utils/url.test.ts", "src/request.test.ts", "src/utils/url.plus-hidden.test.ts"]],
        "hidden_test": ("src/utils/url.plus-hidden.test.ts", PLUS_HIDDEN_TEST),
        "frozen": ["src/utils/url.test.ts", "src/request.test.ts"],
        "mutate": ("src/utils/url.ts", "value = value.replace(/\\+/g, ' ')", "value = value.replace(/\\+/, ' ')"),
    },
    # Bug two definitions below a common name (c.req.param -> HonoRequest
    # #getDecodedParam -> tryDecodeURIComponent -> tryDecode): rg on the name
    # returns 170+ hits, the definitions lead straight to it.
    "hono-symptom-decode": {
        "kind": "test",
        "prompt": "",
        "checks": [VP + ["src/utils/url.test.ts", "src/request.test.ts", "src/utils/url.decode-hidden.test.ts"]],
        "hidden_test": ("src/utils/url.decode-hidden.test.ts", DECODE_HIDDEN_TEST),
        "frozen": ["src/utils/url.test.ts", "src/request.test.ts"],
        "mutate": ("src/utils/url.ts", "return str.replace(/(?:%[0-9A-Fa-f]{2})+/g, (match) => {",
                   "return str.replace(/%[0-9A-Fa-f]{2}/g, (match) => {"),
    },
    # Type members without naming the class or its file (describe_symbol).
    "hono-describe-req": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "members",
        "prompt": "List the public methods and getters of the type of c.req at src/hono-base.ts line 392.",
        "expected": ["param", "query", "queries", "header", "parseBody", "json", "text", "arrayBuffer", "bytes",
                     "blob", "formData", "addValidatedData", "valid", "url", "method", "matchedRoutes", "routePath"],
        # A getter with a computed (symbol) name: listing it or not both pass.
        "optional": ["[GET_MATCH_RESULT]", "GET_MATCH_RESULT"],
    },
    # Structure of a 560-line class with long JSDoc blocks (file_outline).
    "hono-outline-hono": {
        "kind": "answer",
        "compare": "names",
        "answer_key": "methods",
        "prompt": "List the public methods of class Hono in src/hono-base.ts with their lines.",
        "expected": ["route:228", "basePath:267", "onError:291", "notFound:311", "mount:352", "fetch:498",
                     "request:518", "fire:555"],
        # on/use are declared as properties and assigned arrow functions in the
        # constructor; either reading of the prompt passes.
        "optional": ["on:129", "use:130", "on:163", "use:177"],
    },
    # Declarations of a name whose files are unknown (search_symbols): the
    # spelling also appears in re-exports, imports, tests, an interface
    # property and the type UpgradeWebSocket.
    "hono-search-upgrade": {
        "kind": "answer",
        "compare": "sites",
        "answer_key": "sites",
        "prompt": "List the runtime implementations of upgradeWebSocket under src.",
        "expected": ["src/adapter/bun/websocket.ts:59", "src/adapter/cloudflare-workers/websocket.ts:8",
                     "src/adapter/deno/websocket.ts:7"],
    },
    # A new middleware that lost its imports: seven names from five modules
    # (refactor's add-missing-imports, check_errors, search_symbols).
    "hono-imports-guard": {
        "kind": "test",
        "prompt": "Fix the type errors in src/middleware/session-guard/index.ts without changing its logic.",
        "checks": [
            ["node", "node_modules/typescript/bin/tsc", "-p", "tsconfig.build.json", "--noEmit"],
            VP + ["src/middleware/session-guard/index.hidden.test.ts"],
        ],
        "hidden_test": ("src/middleware/session-guard/index.hidden.test.ts", SESSION_GUARD_HIDDEN_TEST),
        "require": [("src/middleware/session-guard/index.ts", r"export const sessionGuard = \(options: \{ cookie: string; secret: string; header\?: string \}\): MiddlewareHandler => \{\n  return async \(c, next\) => \{\n    const raw = getCookie\(c, options.cookie\)")],
        "frozen": [],
        "add": [("src/middleware/session-guard/index.ts", SESSION_GUARD)],
    },
}

# Ordinary developer wording. No tool names, and none of the server-instruction slogans.
_PLAIN = {
    "hono-plain-callers": (
        "hono-callers-mergepath",
        "src/utils/url.ts にある mergePath を呼んでいる関数とメソッドを全部挙げてください。"
        "src/client/utils.ts にある別の mergePath は対象外です。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"functions":["Name"]}',
    ),
    "hono-plain-impl": (
        "hono-router-count",
        "src/router.ts の Router にメソッドを足す必要があります。"
        "src 以下で、そのインターフェースを直接または間接に実装しているクラスを全部挙げてください。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"classes":["ClassName"]}',
    ),
    "hono-plain-refs": (
        "hono-bug-optional-routes",
        "src/utils/url.ts の checkOptionalParameter が、別名で import された箇所も含めてどこで使われているか列挙してください。"
        "宣言そのものは除き、import と呼び出しを含めてください。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"sites":["src/path/file.ts:line"]}',
    ),
    "hono-plain-def": (
        "hono-bug-mergepath",
        "src/hono-base.ts の 271 行目で subApp._basePath に代入している呼び出しは、どの宣言を実行しますか。"
        "同じような名前のヘルパーが他にもあります。"
        "ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"path":"repo/relative/file.ts","line":N}',
    ),
    "hono-plain-rename": (
        "hono-rename-mergepath",
        "src/utils/url.ts の mergePath という関数の名前を joinRoutePath に変えてください。"
        "実際の呼び出しと、それを import しているテストも合わせて更新してください。"
        "src/client/utils.ts の mergePath は名前を変えないでください。"
        "テストを弱めたり削除したりしないでください。"
        "`pnpm exec vp test --run src/utils/url.test.ts` が通ること。",
    ),
}
_PLAIN.update({
    "hono-plain-contract": (
        "hono-contract-optional",
        "src/utils/url.ts の checkOptionalParameter は、省略可能なパラメータが無いとき null を返しています。"
        "null ではなく空配列を返すように変えてください。呼び出している側もすべて新しい戻り値に合わせて直し、"
        "ルーティングの動作は今と変えないでください。"
        "src/utils/url.test.ts の checkOptionalParameter の期待値は新しい仕様に合わせて更新してください。他のテストは弱めないでください。"
        "`pnpm exec vp test --run src/router src/utils/url.test.ts` が通ること。",
    ),
    "hono-plain-iface": (
        "hono-iface-size",
        "src/router.ts の Router インターフェースに、add() で登録したルート数を返す size(): number を追加してください。"
        "src 以下で Router を直接または間接に実装しているクラスすべてに実装してください。"
        "`pnpm exec tsc -p tsconfig.build.json --noEmit` が通ること。",
    ),
    "hono-plain-describe": (
        "hono-describe-req",
        "src/hono-base.ts の 392 行目にある c.req の型には、どんな public メソッドとゲッターがありますか。全部挙げてください。"
        "# や private のものは除きます。ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"members":["name"]}',
    ),
    "hono-plain-outline": (
        "hono-outline-hono",
        "src/hono-base.ts の Hono クラスの public メソッドを、宣言の行番号付きで全部挙げてください。"
        "メソッド構文のものと、アロー関数を代入したプロパティが対象です。constructor、get や post のような型宣言だけのプロパティ、# や private のものは除きます。"
        "行番号はメソッド名が書かれている行です。ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"methods":["name:line"]}',
    ),
    "hono-plain-search": (
        "hono-search-upgrade",
        "src 以下で、ランタイムごとの upgradeWebSocket の実装を宣言している場所を全部挙げてください。"
        "定数や関数として宣言している行が対象です。import、再エクスポート、テスト、インターフェースのプロパティ、"
        "deno.d.ts の型宣言、src/helper/websocket の内部関数は除きます。ファイルは変更しないでください。"
        '最後は次の JSON だけ返してください。{"sites":["src/path/file.ts:line"]}',
    ),
    "hono-plain-imports": (
        "hono-imports-guard",
        "新しく書いた src/middleware/session-guard/index.ts は import が足りず、型エラーでコンパイルできません。"
        "処理の中身は変えずに、必要な import を補って直してください。"
        "`pnpm exec tsc -p tsconfig.build.json --noEmit` が通ること。",
    ),
    "hono-plain-symptom": (
        "hono-symptom-plus",
        "Hono アプリで /search?q=a+b+c にアクセスして c.req.query('q') を読むと 'a b+c' になります。"
        "'a b c' になるはずです。原因を見つけて直してください。テストは変更しないでください。",
    ),
    "hono-plain-decode": (
        "hono-symptom-decode",
        "Hono アプリで app.get('/posts/:title', ...) のルートに /posts/%E3%81%82%ZZ でアクセスし、"
        "c.req.param('title') を読むと '%E3%81%82%ZZ' のままになります。"
        "デコードできない %ZZ はそのまま残し、正しい部分はデコードして 'あ%ZZ' になるはずです。"
        "原因を見つけて直してください。テストは変更しないでください。",
    ),
})
for _plain_id, (_base_id, _prompt) in _PLAIN.items():
    TASKS[_plain_id] = {**TASKS[_base_id], "prompt": _prompt, "oracle_as": _base_id}

TASK_FILES = {
    "hono-rename-mergepath": ["src/utils/url.ts"],
    "hono-bug-trailing-slash": ["src/utils/url.ts"],
    "hono-router-count": ["src/router.ts"] + [path for path, *_ in EXTRA_BOARDS],
    "hono-bug-mergepath": [
        "src/hono-base.ts",
        "src/utils/url.ts",
        "src/utils/join.ts",
        "src/utils/join-bridge.ts",
        "src/utils/joinBase.ts",
    ],
    "hono-bug-optional-routes": ["src/utils/url.ts"],
    "hono-callers-mergepath": ["src/utils/url.ts"],
    "hono-contract-optional": ["src/utils/url.ts", "src/router/trie-router/router.ts",
                               "src/router/reg-exp-router/router.ts", "src/router/linear-router/router.ts"],
    "hono-iface-size": ["src/router.ts"] + [path for path, *_ in EXTRA_BOARDS],
    "hono-symptom-plus": ["src/utils/url.ts"],
    "hono-symptom-decode": ["src/utils/url.ts"],
    "hono-describe-req": ["src/hono-base.ts", "src/request.ts"],
    "hono-outline-hono": ["src/hono-base.ts"],
    "hono-imports-guard": ["src/middleware/session-guard/index.ts"],
    "hono-search-upgrade": ["src/adapter/bun/websocket.ts", "src/adapter/cloudflare-workers/websocket.ts",
                            "src/adapter/deno/websocket.ts"],
}
for _plain_id, (_base_id, _prompt) in _PLAIN.items():
    TASK_FILES[_plain_id] = list(TASK_FILES[_base_id])
GROUPS = {
    "rename": ["hono-rename-mergepath"],
    "control": ["hono-bug-trailing-slash"],
    "impl": ["hono-router-count"],
    "def": ["hono-bug-mergepath"],
    "refs": ["hono-bug-optional-routes"],
    "callers": ["hono-callers-mergepath"],
    "plain-callers": ["hono-plain-callers"],
    "plain-impl": ["hono-plain-impl"],
    "plain-refs": ["hono-plain-refs"],
    "plain-def": ["hono-plain-def"],
    "plain-rename": ["hono-plain-rename"],
    "plain-contract": ["hono-plain-contract"],
    "plain-iface": ["hono-plain-iface"],
    "plain-symptom": ["hono-plain-symptom"],
    "plain-decode": ["hono-plain-decode"],
    "plain-describe": ["hono-plain-describe"],
    "plain-outline": ["hono-plain-outline"],
    "plain-imports": ["hono-plain-imports"],
    "plain-search": ["hono-plain-search"],
}
WARMUP_FILES = ["src/compose.ts"]
WARMUP_PROMPT = (
    "Use get_definition on the name compose in src/compose.ts. "
    "Reply with the file and line of that declaration only. Do not modify any file."
)


def go_env(cache: Path) -> dict:
    cache.mkdir(parents=True, exist_ok=True)
    env = os.environ.copy()
    node = str(NODE_BIN)
    parts = env.get("PATH", "").split(os.pathsep)
    if node not in parts:
        env["PATH"] = env.get("PATH", "") + os.pathsep + node
    return env


def prebuild(task_id: str, work: Path, env: dict) -> None:
    return None


def make_workspace(dest: Path) -> None:
    head = mcp.run(["git", "rev-parse", "HEAD"], CORPUS).stdout.strip()
    if not head.startswith(CORPUS_COMMIT):
        raise RuntimeError(f"hono is {head}, want {CORPUS_COMMIT}")
    proc = mcp.run(["git", "clone", "--quiet", str(CORPUS), str(dest)], CORPUS, timeout=180)
    if proc.returncode:
        raise RuntimeError(proc.stderr[-400:])
    env = os.environ.copy()
    node = str(NODE_BIN)
    if node not in env.get("PATH", "").split(os.pathsep):
        env["PATH"] = env.get("PATH", "") + os.pathsep + node
    env["TMPDIR"] = "/tmp"
    env.pop("TMP", None)
    env.pop("TEMP", None)
    proc = mcp.run(["pnpm", "install", "--offline", "--frozen-lockfile"], dest, timeout=180, env=env)
    if proc.returncode:
        raise RuntimeError((proc.stdout + proc.stderr)[-400:])
    (dest / "AGENTS.md").write_text(mcp.AGENTS)


# Expected answers come from the TypeScript compiler (hono_oracle.py), never
# from codeveloce itself: an MCP-derived answer key failed baselines for
# listing test references, a class expression, or unqualified method names.
ORACLE_QUESTIONS = {
    "hono-router-count": ("impls", "src/router.ts", "Router"),
    "hono-bug-optional-routes": ("refs", "src/utils/url.ts", "checkOptionalParameter"),
    "hono-callers-mergepath": ("callers", "src/utils/url.ts", "mergePath"),
}
_ORACLE_CACHE: dict[tuple[str, str, str], dict] = {}


def _oracle_answer(work: Path, base_id: str, question: tuple[str, str, str]) -> dict:
    import hashlib
    import hono_oracle
    state = mcp.run(["git", "diff", "HEAD"], work).stdout + mcp.run(["git", "status", "--porcelain"], work).stdout
    key = (str(work), base_id, hashlib.sha256(state.encode()).hexdigest())
    if key not in _ORACLE_CACHE:
        found = hono_oracle.oracle(work, *question)
        if question[0] == "callers":
            # Calls inside anonymous test callbacks have no function name.
            found["expected"] = [name for name in found["expected"] if name != "(module)"]
        _ORACLE_CACHE[key] = found
    return _ORACLE_CACHE[key]


def grade(task_id: str, work: Path, answer: str, cache: Path | None = None) -> dict:
    task = TASKS[task_id]
    kind = task["kind"]
    if kind == "answer":
        expected = task.get("expected")
        optional: list[str] = []
        if expected is None:
            base_id = task.get("oracle_as", task_id)
            question = ORACLE_QUESTIONS.get(base_id)
            if question is None:
                raise RuntimeError(f"no expected for {base_id}")
            answer_set = _oracle_answer(work, base_id, question)
            expected, optional = answer_set["expected"], answer_set["optional"]
        if isinstance(task.get("expected"), list):
            optional = task.get("optional", [])
        if task["compare"] == "names":
            return mcp.grade_names(task, expected, optional, answer)
        return mcp.grade_answer({**task, "expected": expected}, answer)
    if kind == "test":
        import re
        hidden = task.get("hidden_test")
        if hidden:
            (work / hidden[0]).write_text(hidden[1])
        for rel, pattern in task.get("require", []):
            target = work / rel
            if not target.exists() or not re.search(pattern, target.read_text()):
                return {"passed": False, "detail": f"{rel} does not match {pattern}"}
        changed = set(mcp.run(["git", "diff", "--name-only", "HEAD", "--"], work).stdout.splitlines())
        frozen_ok = not (changed & set(task.get("frozen", [])))
        env = go_env(cache or work / ".cache")
        for check in task.get("checks", [task.get("test")]):
            try:
                proc = mcp.run(check, work, timeout=300, env=env)
            except subprocess.TimeoutExpired:
                return {"passed": False, "detail": "test timeout", "check": check}
            if proc.returncode:
                return {"passed": False, "frozen_ok": frozen_ok, "exit": proc.returncode, "check": check,
                        "tail": (proc.stdout + proc.stderr)[-600:]}
        return {"passed": frozen_ok, "frozen_ok": frozen_ok, "exit": 0}
    if kind == "rename":
        try:
            proc = mcp.run(task["test"], work, timeout=300)
        except subprocess.TimeoutExpired:
            return {"passed": False, "detail": "test timeout"}
        url = (work / "src/utils/url.ts").read_text()
        client = (work / "src/client/utils.ts").read_text()
        ok = (proc.returncode == 0 and "export const joinRoutePath" in url
              and "export const mergePath" not in url and "export const mergePath" in client)
        return {"passed": ok, "exit": proc.returncode, "tail": (proc.stdout + proc.stderr)[-400:]}
    raise RuntimeError(task_id)


def _edit(work: Path, rel: str, fn) -> None:
    path = work / rel
    path.write_text(fn(path.read_text()))


def oracle_fix(task_id: str, work: Path) -> None:
    """A correct edit for each edit task, so --verify-tasks proves the grader accepts it."""
    base = TASKS[task_id].get("oracle_as", task_id)
    if base == "hono-contract-optional":
        _edit(work, "src/utils/url.ts", lambda t: t.replace(
            "export const checkOptionalParameter = (path: string): string[] | null => {",
            "export const checkOptionalParameter = (path: string): string[] => {").replace(
            "    return null\n  }\n\n  const segments = path.split('/')",
            "    return []\n  }\n\n  const segments = path.split('/')"))
        for rel in ["src/router/trie-router/router.ts", "src/router/reg-exp-router/router.ts",
                    "src/router/linear-router/router.ts"]:
            _edit(work, rel, lambda t: t.replace(
                "expandOptional(path) || [path]",
                "(expandOptional(path).length ? expandOptional(path) : [path])"))
        _edit(work, "src/utils/url.test.ts", lambda t: "\n".join(
            row.replace(").toBeNull()", ").toEqual([])") if "checkOptionalParameter(" in row else row
            for row in t.split("\n")))
    elif base == "hono-iface-size":
        _edit(work, "src/router.ts", lambda t: t.replace(
            "   * The name of the router.\n   */\n  name: string\n",
            "   * The name of the router.\n   */\n  name: string\n  size(): number\n", 1))
        files = [f"src/router/{d}/router.ts" for d in
                 ["linear-router", "pattern-router", "reg-exp-router", "smart-router", "trie-router"]]
        files += ["src/router/reg-exp-router/prepared-router.ts"] + [p for p, *_ in EXTRA_BOARDS]
        for rel in files:
            _edit(work, rel, lambda t: t.replace(
                "  add(method: string, path: string, handler: T) {",
                "  #count = 0\n  size(): number {\n    return this.#count\n  }\n"
                "  add(method: string, path: string, handler: T) {\n    this.#count++", 1))
    elif base == "hono-imports-guard":
        _edit(work, "src/middleware/session-guard/index.ts", lambda t: (
            "import { getCookie, setCookie, deleteCookie } from '../../helper/cookie'\n"
            "import { HTTPException } from '../../http-exception'\n"
            "import type { MiddlewareHandler } from '../../types'\n"
            "import { timingSafeEqual } from '../../utils/buffer'\n"
            "import { encodeBase64 } from '../../utils/encode'\n\n" + t))
    elif base == "hono-symptom-decode":
        rel, before, after = TASKS[base]["mutate"]
        _edit(work, rel, lambda t: t.replace(after, before, 1))
    elif base == "hono-symptom-plus":
        _edit(work, "src/utils/url.ts", lambda t: t.replace(
            "value = value.replace(/\\+/, ' ')", "value = value.replace(/\\+/g, ' ')"))
    elif base == "hono-bug-trailing-slash":
        rel, before, after = TASKS[base]["mutate"]
        _edit(work, rel, lambda t: t.replace(after, before, 1))
    elif base == "hono-rename-mergepath":
        # Rename the declaration and every use the compiler resolves to it.
        import re
        import hono_oracle
        url = (work / "src/utils/url.ts").read_text().split("\n")
        decl = next(i for i, row in enumerate(url, 1) if row.startswith("export const mergePath"))
        sites = hono_oracle.oracle(work, "refs", "src/utils/url.ts", "mergePath")["expected"]
        rows: dict[str, set[int]] = {"src/utils/url.ts": {decl}}
        for site in sites:
            rel, line = site.rsplit(":", 1)
            rows.setdefault(rel, set()).add(int(line))
        for rel, numbers in rows.items():
            lines = (work / rel).read_text().split("\n")
            for n in numbers:
                lines[n - 1] = re.sub(r"\bmergePath\b", "joinRoutePath", lines[n - 1])
            (work / rel).write_text("\n".join(lines))
    else:
        raise RuntimeError(f"no reference fix for {task_id}")


def verify_tasks() -> int:
    """Every task: answer keys come from the compiler and the grader separates
    right from wrong; edit tasks fail as planted and pass with oracle_fix."""
    import json
    import shutil
    import subprocess as sp
    import sys
    import tempfile
    failures = 0
    only = [arg for arg in sys.argv[2:] if not arg.startswith("-")]
    for task_id, task in TASKS.items():
        if task_id not in _PLAIN or (only and task_id not in only):
            continue
        dest = Path(tempfile.mkdtemp(prefix="hono-verify-"))
        shutil.rmtree(dest)
        try:
            make_workspace(dest)
            for rel, before, after in mcp.mutations(task):
                text = (dest / rel).read_text()
                assert text.count(before) == 1, (task_id, rel)
                (dest / rel).write_text(text.replace(before, after, 1))
            for rel, body in task.get("add", []):
                (dest / rel).parent.mkdir(parents=True, exist_ok=True)
                (dest / rel).write_text(body)
            sp.run(["git", "add", "-A"], cwd=dest, capture_output=True)
            sp.run(["git", "-c", "user.name=b", "-c", "user.email=b@x", "commit", "-qm", "plant"], cwd=dest, capture_output=True)
            if task["kind"] == "answer":
                if isinstance(task.get("expected"), list):
                    field = task["answer_key"]
                    right = json.dumps({field: task["expected"]})
                    wrong = json.dumps({field: task["expected"][:-1]})
                elif task.get("expected") is not None:
                    expected = task["expected"]
                    right, wrong = json.dumps(expected), json.dumps({**expected, "line": expected["line"] + 1})
                else:
                    base = task["oracle_as"]
                    key = _oracle_answer(dest, base, ORACLE_QUESTIONS[base])["expected"]
                    field = task.get("answer_key", "sites")
                    right, wrong = json.dumps({field: key}), json.dumps({field: key[:-1]})
                good, bad = grade(task_id, dest, right)["passed"], grade(task_id, dest, wrong)["passed"]
                status = "ok" if good and not bad else "FAIL"
                print(f"{task_id}: right={good} wrong={bad} {status}", flush=True)
            else:
                before = grade(task_id, dest, "")
                if task.get("hidden_test"):
                    (dest / task["hidden_test"][0]).unlink(missing_ok=True)
                oracle_fix(task_id, dest)
                after = grade(task_id, dest, "")
                status = "ok" if not before["passed"] and after["passed"] else "FAIL"
                print(f"{task_id}: planted={before['passed']} fixed={after['passed']} {status} "
                      f"{'' if status == 'ok' else after}", flush=True)
            failures += status != "ok"
        finally:
            shutil.rmtree(dest, ignore_errors=True)
    return failures


if __name__ == "__main__":
    import sys
    if "--verify-tasks" in sys.argv:
        raise SystemExit(verify_tasks())
    raise SystemExit(__doc__)
