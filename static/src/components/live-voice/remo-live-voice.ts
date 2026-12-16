// <remo-live-voice>: ライブ操作の声の入力（ホスト GUI のページだけ。リモートの Web UI には置かない。FR-LV08〜LV11）。
// マイクのボタンで、声の入力を始める／止める。流れ（docs/architecture/frontend.md §6 の方針: 状態とロジックはサーバーが持つ）:
//   1. POST {start-url}（mode）→ {id}（サーバーが OpenAI のリアルタイムの文字起こしへ WebSocket をつなぐ。使えないときは problem+json の detail を表示）
//   2. マイクの音を 16bit PCM・24 kHz・モノラルにして、100 ms ごとに POST {start-url}/{id}/audio へ順番に送る（待ってから次を送る）
//   3. 300 ms ごとに GET {start-url}/{id} で、話している途中の文字（partial）・確定した発話（heard）・状態を取って表示する
//   4. 止めるとき: マイクを止め、送り終えてから DELETE {start-url}/{id}。DELETE を送るのは、止めるボタン・要素がページから外れたとき（disconnectedCallback）・
//      ページを離れる／再読み込みするとき（pagehide。keepalive の fetch）・音声の送信や状態の取得に失敗して続けられなくなったとき。
// 文字起こしから動き出すタスクの状態・停止ボタンは、ページの別の部分（#live-panel）が持つ。ここは声の入力だけ。
// スタイルは Shadow DOM の `css` だけで、`style` 属性・`<style>` は使わない（CSP。§6.3・§7.1）。音声・文字起こしはログに出さない。
import { LitElement, css, html, nothing } from "lit";
import { createLogger } from "../lib/logger";
import { CaptureError, startCapture, type Capture, type CaptureFactory } from "./capture";
import { parseStartedId, parseVoiceSnapshot, problemDetailOf, type VoiceSnapshot } from "./protocol";

const log = createLogger("live-voice");

export const POLL_INTERVAL_MS = 300;
// 送信待ちのチャンクがこれを超えたら（100 ms × 100 = 10 秒分）、通信が追いつかないとして止める（音声を捨てて続けることはしない）。
export const MAX_QUEUED_CHUNKS = 100;
// 状態の取得に続けて失敗してよい回数。
const MAX_POLL_FAILURES = 5;

export type VoicePhase = "idle" | "starting" | "listening" | "speaking" | "stopping";

const captureFailureTexts: Record<string, string> = {
  unsupported: "この画面ではマイクを使えません。文字で指示してください。",
  denied: "マイクの使用が許可されていません。Windows の設定（プライバシーとセキュリティ → マイク）で、このアプリにマイクを許可してください。",
  no_device: "マイクが見つかりません。マイクをつないでから、もう一度押してください。",
  unavailable: "マイクを開始できませんでした。ほかのアプリがマイクを使っていないか確認してください。",
};

// サーバーのセッションが無い（404。閉じられた）ときに出す文。サーバーが理由（error_message）を返せたときは、そちらを出す。
const SESSION_ENDED_TEXT = "声の入力は終わっています。もう一度押してください。";
const SESSION_ENDED_CODE = "session_ended";

const MODE_INPUT_SELECTOR = 'input[name="mode"]:checked';

// problemDetail は失敗の応答の problem+json の detail（利用者向けの固定文）。読めなければ fallback。
async function problemDetail(response: Response, fallback: string): Promise<string> {
  try {
    return problemDetailOf(await response.json(), fallback);
  } catch {
    return fallback; // 本文が JSON でない
  }
}

const micIcon = () => html`<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
  <path d="M12 15.5C14.21 15.5 16 13.71 16 11.5V6C16 3.79 14.21 2 12 2C9.79 2 8 3.79 8 6V11.5C8 13.71 9.79 15.5 12 15.5Z"></path>
  <path d="M4 11.5C4 15.92 7.58 19.5 12 19.5C16.42 19.5 20 15.92 20 11.5"></path>
  <path d="M12 19.5V22"></path>
</svg>`;

export class RemoLiveVoice extends LitElement {
  static properties = {
    startUrl: { attribute: "start-url" },
    mode: {},
    phase: { state: true },
    partial: { state: true },
    heard: { state: true },
    notice: { state: true },
  };

  static styles = css`
    :host {
      display: block;
    }
    .row {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 0.5rem 1rem;
    }
    button {
      position: relative;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      gap: 0.5rem;
      box-sizing: border-box;
      height: 2.5rem;
      padding: 0 1rem;
      border: 1px solid transparent;
      border-radius: var(--r-full);
      background: var(--accent);
      color: var(--bone);
      font: inherit;
      font-size: 1rem;
      font-weight: 600;
      white-space: nowrap;
      cursor: pointer;
    }
    button:hover {
      opacity: 0.9;
    }
    button:disabled {
      opacity: 0.4;
      cursor: not-allowed;
    }
    button[aria-pressed="true"] {
      border-color: var(--danger-line-strong);
      background: transparent;
      color: var(--danger);
    }
    button:focus-visible {
      outline: 3px solid var(--focus);
      outline-offset: 2px;
    }
    .icon {
      width: 20px;
      height: 20px;
      flex-shrink: 0;
    }
    .status {
      font-size: 0.875rem;
      color: var(--ink);
    }
    .transcript {
      margin-top: 0.75rem;
      font-size: 0.875rem;
      color: var(--ink);
    }
    .transcript h3 {
      margin: 0 0 0.25rem;
      font-size: 0.875rem;
      font-weight: 600;
    }
    .heard {
      margin: 0;
      padding-left: 1.25rem;
    }
    .heard li {
      overflow-wrap: anywhere;
    }
    /* 話している途中の文字は、確定していないので薄く出す（確定すると heard に移る）。 */
    .partial {
      margin: 0.25rem 0 0;
      color: var(--mute);
      overflow-wrap: anywhere;
    }
    .notice {
      margin: 0.75rem 0 0;
      padding: var(--s-3) var(--s-4);
      border-radius: var(--r-md);
      background: var(--surface-sel);
      border: 1px solid var(--danger-line);
      font-size: 0.875rem;
      color: var(--ink);
    }
  `;

  declare startUrl: string;
  declare mode: string;
  declare phase: VoicePhase;
  declare partial: string;
  declare heard: string[];
  declare notice: string;

  // マイクの取り込み（テストは偽の取り込みに差し替える）。
  captureFactory: CaptureFactory = startCapture;

  private sessionId = "";
  private capture: Capture | null = null;
  private queue: Uint8Array<ArrayBuffer>[] = [];
  private pumping: Promise<void> | null = null;
  private pollTimer = 0;
  private lastSeq = -1;
  private pollFailures = 0;
  // 世代。止める・終わるたびに増やし、古い世代の応答（遅れて届く poll など）を捨てる。
  private generation = 0;

  constructor() {
    super();
    this.startUrl = "";
    this.mode = "act";
    this.phase = "idle";
    this.partial = "";
    this.heard = [];
    this.notice = "";
  }

  connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener("pagehide", this.onPageHide);
  }

  disconnectedCallback(): void {
    super.disconnectedCallback();
    window.removeEventListener("pagehide", this.onPageHide);
    // ページの遷移・同意の取り消し（カードの差し替え）で外れたら、画面は無いが、マイクとサーバーのセッションは閉じる。
    if (this.phase !== "idle") {
      void this.stop();
    }
  }

  // ウィンドウの再読み込み・閉じるでは、非同期の後始末（stop）を待てない。ブラウザーが終わらせてもリクエストを続ける keepalive の DELETE で、
  // サーバーのセッションだけ閉じる（同一オリジン・CSP 内。マイクはページと一緒に止まる）。まだ id が無い始動中は何もしない。
  private onPageHide = (): void => {
    if (this.phase === "idle" || !this.sessionId) {
      return;
    }
    void fetch(this.sessionUrl(), { method: "DELETE", keepalive: true }).catch(() => undefined);
  };

  // 声から始めるタスクの方式。ページのやり方の選択（name="mode" のラジオ）があればそれ、無ければ mode 属性。
  private currentMode(): string {
    const picked = document.querySelector<HTMLInputElement>(MODE_INPUT_SELECTOR);
    return picked?.value || this.mode || "act";
  }

  private sessionUrl(suffix = ""): string {
    return `${this.startUrl}/${encodeURIComponent(this.sessionId)}${suffix}`;
  }

  async start(): Promise<void> {
    if (this.phase !== "idle") {
      return;
    }
    const generation = ++this.generation;
    this.phase = "starting";
    this.notice = "";
    this.partial = "";
    this.heard = [];
    this.lastSeq = -1;
    this.pollFailures = 0;
    this.queue = [];
    this.sessionId = "";

    let id: string;
    try {
      const response = await fetch(this.startUrl, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded" },
        body: new URLSearchParams({ mode: this.currentMode() }),
      });
      if (!response.ok) {
        throw new Error(await problemDetail(response, "声の入力を始められませんでした。"));
      }
      const started = parseStartedId(await response.json());
      if (started === null) {
        throw new Error("声の入力を始められませんでした。");
      }
      id = started;
    } catch (error) {
      if (generation === this.generation) {
        this.fail(error instanceof Error && error.message ? error.message : "声の入力を始められませんでした。");
      }
      return;
    }
    this.sessionId = id;
    if (generation !== this.generation) {
      void this.release(id); // 始めている間に止められた（取り込みの前に、サーバーのセッションを閉じる）
      return;
    }

    try {
      this.capture = await this.captureFactory((chunk) => this.enqueue(chunk, generation));
    } catch (error) {
      if (generation === this.generation) {
        await this.release(id);
        this.fail(captureFailureTexts[error instanceof CaptureError ? error.failure : "unavailable"]);
      }
      return;
    }
    if (generation !== this.generation) {
      void this.capture.stop();
      this.capture = null;
      return;
    }
    this.phase = "listening";
    this.schedulePoll(generation);
  }

  // stop は声の入力を終える（マイクを止め、送り終えてから、サーバーのセッションを閉じる）。実行中のタスクは止めない。
  async stop(): Promise<void> {
    if (this.phase === "idle" || this.phase === "stopping") {
      return;
    }
    const id = this.sessionId;
    const capture = this.capture;
    this.phase = "stopping";
    this.generation++; // 以降の poll・チャンクの結果は捨てる
    window.clearTimeout(this.pollTimer);
    this.capture = null;
    if (capture) {
      await capture.stop().catch((error) => log.warn("capture stop failed", error));
    }
    await this.pumping?.catch(() => undefined); // 取り込みの最後の端数まで送り終える
    this.queue = [];
    if (id) {
      await this.release(id);
    }
    this.phase = "idle";
  }

  // release はサーバーのセッションを閉じる（失敗しても、画面は進める。サーバーは idle・キルスイッチでも閉じる）。
  private async release(id: string): Promise<void> {
    try {
      await fetch(`${this.startUrl}/${encodeURIComponent(id)}`, { method: "DELETE" });
    } catch (error) {
      log.warn("voice session delete failed", error);
    }
  }

  // fail は声の入力を始められなかった・途中で続けられなくなったときの後始末（マイクを止め、メッセージを出して idle に戻る）。
  private fail(message: string): void {
    this.generation++;
    window.clearTimeout(this.pollTimer);
    const capture = this.capture;
    this.capture = null;
    void capture?.stop().catch(() => undefined);
    this.queue = [];
    this.notice = message;
    this.phase = "idle";
  }

  // ---- 送信（順番に・待ちながら） ----

  private enqueue(chunk: Uint8Array<ArrayBuffer>, generation: number): void {
    if (generation !== this.generation && this.phase !== "stopping") {
      return;
    }
    if (this.queue.length >= MAX_QUEUED_CHUNKS) {
      const id = this.sessionId;
      this.fail("通信が追いつかないため、声の入力を止めました。");
      void this.release(id);
      return;
    }
    this.queue.push(chunk);
    this.pumping ??= this.pump(generation).finally(() => {
      this.pumping = null;
    });
  }

  // pump は queue の先頭から 1 つずつ送り、前のリクエストが終わってから次を送る。
  private async pump(generation: number): Promise<void> {
    while (this.queue.length > 0) {
      const chunk = this.queue.shift() as Uint8Array<ArrayBuffer>;
      const id = this.sessionId;
      try {
        const response = await fetch(this.sessionUrl("/audio"), {
          method: "POST",
          headers: { "Content-Type": "application/octet-stream" },
          body: chunk,
        });
        if (!response.ok) {
          const detail = await problemDetail(response, "声を送れませんでした。");
          if (generation === this.generation) {
            await this.endAfterRejectedUpload(id, detail);
          }
          return;
        }
      } catch (error) {
        log.warn("audio post failed", error);
        if (generation === this.generation) {
          this.fail("声を送れませんでした。通信を確認して、もう一度押してください。");
          void this.release(id);
        }
        return;
      }
    }
  }

  // endAfterRejectedUpload は音声の送信がサーバーに断られたとき（404・409・503 など）の終わり方。断った理由は、サーバーがセッションを閉じた
  // 本当の理由（error_message）かもしれないので、失敗にする前に状態を 1 回だけ取り、閉じていればその理由を出す。
  private async endAfterRejectedUpload(id: string, detail: string): Promise<void> {
    const generation = ++this.generation; // この間、poll・新しいチャンクは捨てる
    window.clearTimeout(this.pollTimer);
    const snapshot = await this.fetchSnapshot();
    if (generation !== this.generation) {
      return; // 取得している間に止められた
    }
    if (snapshot?.state === "closed") {
      this.closeFromServer(snapshot);
      return;
    }
    this.fail(detail);
    void this.release(id);
  }

  // ---- 状態の取得 ----

  private schedulePoll(generation: number): void {
    this.pollTimer = window.setTimeout(() => void this.poll(generation), POLL_INTERVAL_MS);
  }

  // fetchSnapshot は GET {start-url}/{id} の結果。取れなかった・形が違うときは null。404（サーバーが閉じて、もう無い）は、理由の分からない「閉じた」。
  private async fetchSnapshot(): Promise<VoiceSnapshot | null> {
    try {
      const response = await fetch(this.sessionUrl(), { headers: { Accept: "application/json" } });
      if (response.ok) {
        return parseVoiceSnapshot(await response.json());
      }
      if (response.status === 404) {
        return { seq: this.lastSeq, state: "closed", partial: "", heard: this.heard, taskId: "", error: SESSION_ENDED_CODE, errorMessage: SESSION_ENDED_TEXT };
      }
    } catch (error) {
      log.warn("voice poll failed", error);
    }
    return null;
  }

  // closeFromServer はサーバー側で終わった（キルスイッチ・エラー・同意の取り消し・もう無い）セッションの後始末。マイクを止めて、理由を出す。
  private closeFromServer(snapshot: VoiceSnapshot): void {
    this.generation++;
    window.clearTimeout(this.pollTimer);
    if (snapshot.seq !== this.lastSeq) {
      this.lastSeq = snapshot.seq;
      this.heard = snapshot.heard;
    }
    const capture = this.capture;
    this.capture = null;
    void capture?.stop().catch(() => undefined);
    this.queue = [];
    this.partial = "";
    this.notice = snapshot.error ? snapshot.errorMessage || SESSION_ENDED_TEXT : "";
    this.phase = "idle";
  }

  private async poll(generation: number): Promise<void> {
    if (generation !== this.generation) {
      return;
    }
    const snapshot = await this.fetchSnapshot();
    if (generation !== this.generation) {
      return; // 取得している間に止められた
    }
    if (!snapshot) {
      if (++this.pollFailures >= MAX_POLL_FAILURES) {
        const id = this.sessionId;
        this.fail("声の入力の状態を取得できませんでした。通信を確認して、もう一度押してください。");
        void this.release(id);
        return;
      }
      this.schedulePoll(generation);
      return;
    }
    this.pollFailures = 0;
    if (snapshot.state === "closed") {
      this.closeFromServer(snapshot);
      return;
    }
    if (snapshot.seq !== this.lastSeq) {
      this.lastSeq = snapshot.seq;
      this.partial = snapshot.partial;
      this.heard = snapshot.heard;
    }
    this.phase = snapshot.state === "speaking" ? "speaking" : "listening";
    this.schedulePoll(generation);
  }

  // ---- 描画 ----

  private statusText(): string {
    switch (this.phase) {
      case "starting":
        return "マイクを準備しています…";
      case "listening":
        return "聞いています。話しかけてください。";
      case "speaking":
        return "話しているのを聞いています…";
      case "stopping":
        return "止めています…";
      default:
        return "";
    }
  }

  private onToggle(): void {
    if (this.phase === "idle") {
      void this.start();
    } else if (this.phase === "listening" || this.phase === "speaking") {
      void this.stop();
    }
  }

  render() {
    const active = this.phase === "listening" || this.phase === "speaking";
    const busy = this.phase === "starting" || this.phase === "stopping";
    const status = this.statusText();
    return html`
      <div class="row">
        <button type="button" aria-pressed=${active ? "true" : "false"} ?disabled=${busy} @click=${this.onToggle} data-voice-toggle>
          ${micIcon()}${active ? "声の入力を止める" : "声で指示する"}
        </button>
        <span class="status" role="status" data-voice-status=${this.phase}>${status}</span>
      </div>
      ${this.notice ? html`<p class="notice" role="alert" data-voice-notice>${this.notice}</p>` : nothing}
      ${this.heard.length > 0 || this.partial
        ? html`<div class="transcript" data-voice-transcript>
            <h3>聞こえた言葉</h3>
            ${this.heard.length > 0 ? html`<ol class="heard" data-voice-heard>${this.heard.map((line) => html`<li>${line}</li>`)}</ol>` : nothing}
            ${this.partial ? html`<p class="partial" data-voice-partial>${this.partial}</p>` : nothing}
          </div>`
        : nothing}
    `;
  }
}

if (!customElements.get("remo-live-voice")) {
  customElements.define("remo-live-voice", RemoLiveVoice);
}
