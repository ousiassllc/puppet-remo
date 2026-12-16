// E2E の共通部品: テスト専用サーバーの制御エンドポイントのクライアントと、CSP 違反の監視（frontend.md §7.1・§9）。
import { expect, test as base } from "@playwright/test";
import { controlURL } from "./env";

async function request<T>(method: "GET" | "POST", path: string, expectedStatus = 200): Promise<T> {
  const res = await fetch(`${controlURL}${path}`, { method });
  const body = await res.text();
  if (res.status !== expectedStatus) {
    throw new Error(`${method} ${path}: HTTP ${res.status} ${body}`);
  }
  return JSON.parse(body) as T;
}

export interface PendingRequest {
  id: string;
  node_id: string;
  display_name: string;
}

export interface InputCall {
  method: string;
  // 座標は { x, y }、ボタン・操作・文字列はそのまま。
  args: unknown[];
}

// 制御エンドポイントが { x, y } として返す座標の引数を取り出す。
export function asPoint(arg: unknown): { x: number; y: number } {
  if (typeof arg === "object" && arg !== null && "x" in arg && "y" in arg && typeof arg.x === "number" && typeof arg.y === "number") {
    return { x: arg.x, y: arg.y };
  }
  throw new Error(`not a point: ${JSON.stringify(arg)}`);
}

export interface FakeAppState {
  saved: string[];
  document: string;
  menu: "" | "file" | "context";
  dialog: boolean;
  selected: boolean;
}

// ホスト側の操作と読み取り。どれもテスト専用サーバー（ビルドタグ e2e）の制御エンドポイントで、サービスの本物の経路（HostAdmin・
// LeaseManager・キルスイッチ）を呼ぶ。DB の行を直接書かない。
export const host = {
  reset: () => request("POST", "/reset"),
  identify: (as: "registered" | "unregistered") => request("POST", `/identity?as=${as}`),
  pendingRequests: () => request<PendingRequest[]>("GET", "/requests"),
  allow: () => request<{ client_id: string }>("POST", "/requests/allow"),
  lease: () => request<{ held: boolean; kind?: string }>("GET", "/lease"),
  revokeLease: () => request("POST", "/lease/revoke"),
  triggerKillSwitch: () => request("POST", "/killswitch"),
  releaseKillSwitch: () => request("POST", "/killswitch/release"),
  inputs: () => request<InputCall[]>("GET", "/inputs"),
  // 偽のデスクトップ（偽アプリ・別プロセスのウィンドウ。#157）。偽 platform で、Windows 実機の代わりにならない。
  desktop: {
    app: () => request<FakeAppState>("GET", "/desktop/app"),
    foreignWindow: () => request("POST", "/desktop/foreign-window"),
    removeForeignWindow: () => request("POST", "/desktop/foreign-window/remove"),
    crossProcessDialog: (on: boolean) => request("POST", `/desktop/cross-process-dialog?on=${on ? 1 : 0}`),
    ownerlessMenu: (on: boolean) => request("POST", `/desktop/ownerless-menu?on=${on ? 1 : 0}`),
    unprintable: (window: "main" | "menu" | "dialog", on: boolean) => request("POST", `/desktop/unprintable?window=${window}&on=${on ? 1 : 0}`),
    closeTarget: () => request("POST", "/desktop/close-target"),
  },
};

export interface LiveModelState {
  steps: number;
  blocked: boolean;
  owner_notes: string[];
}

export interface LiveMark {
  kind: string;
  // 物理座標（偽のモニターは縮小しないので、スクリーンショットの座標と同じ）。
  x: number;
  y: number;
  text: string;
  to_x?: number;
  to_y?: number;
}

export interface LiveMarks {
  shown: boolean;
  marks: LiveMark[];
  calls: number;
}

export interface RealtimeState {
  connections: number;
  appends: number;
  audio_bytes: number;
  bearer: boolean;
  session_updated: boolean;
}

// ライブ操作（#313）の偽物: 台本つきの OpenAI の Model と偽の Realtime（どちらもテスト専用サーバーの中。実際の OpenAI へは何も送らない）。
export const live = {
  // act: 印 → クリック → 入力 → 最終回答。confirm: 最初にオーナーの承認を求める（取り返しのつかない操作の前）。block: 印のあと、release か取り消しまでモデルが応えない（口を挟む・止めるテスト用）。
  script: (name: "act" | "block" | "confirm") => request("POST", `/live/script?name=${name}`),
  release: () => request("POST", "/live/release"),
  model: () => request<LiveModelState>("GET", "/live/model"),
  marks: () => request<LiveMarks>("GET", "/live/marks"),
  setTranscript: (text: string) => request("POST", `/live/realtime?text=${encodeURIComponent(text)}`),
  realtime: () => request<RealtimeState>("GET", "/live/realtime"),
  // ホストの承認ダイアログ（承認待ちの要求）と、先頭の許可・拒否。
  approvals: () => request<{ id: string; kind: string; actor: string; detail: string }[]>("GET", "/live/approvals"),
  resolveApproval: (allow: boolean) => request("POST", `/live/approvals/resolve?allow=${allow ? 1 : 0}`),
  // 聞いている発話を確定させる（偽の Realtime が completed を返す）。途中の文字が画面に出ている間を、テストが決めるため。
  finishUtterance: () => request("POST", "/live/realtime/finish"),
};

export interface CspViolation {
  url: string;
  directive: string;
  blocked: string;
}

// CSP の監視は、ブラウザが出す 2 つの信号の両方を失敗として扱う（§7.1）:
//  - securitypolicyviolation イベント（ページごとに addInitScript で window に付け、公開した関数で Node 側へ報告する。
//    ナビゲーションで window が作り直されても、init script が毎回付け直す）
//  - コンソールのエラーのうち、Content Security Policy に触れるもの
// 自動のフィクスチャなので、すべてのテストの、すべてのページに効く。テストの終了時に 1 件でもあれば失敗する。
export const test = base.extend<{ cspViolations: CspViolation[] }>({
  cspViolations: [
    async ({ context, page }, use) => {
      const violations: CspViolation[] = [];
      await context.exposeFunction("__reportCspViolation", (v: CspViolation) => {
        violations.push(v);
      });
      await context.addInitScript(() => {
        window.addEventListener(
          "securitypolicyviolation",
          (e) => {
            const report: unknown = Reflect.get(window, "__reportCspViolation");
            if (typeof report === "function") {
              report({ url: location.href, directive: e.violatedDirective, blocked: e.blockedURI });
            }
          },
          true,
        );
      });
      page.on("console", (m) => {
        if (m.type() === "error" && /content security policy/i.test(m.text())) {
          violations.push({ url: page.url(), directive: "console", blocked: m.text() });
        }
      });
      await use(violations);
      expect(violations, "CSP violations (securitypolicyviolation / console errors)").toEqual([]);
    },
    { auto: true },
  ],
});

export { expect };
