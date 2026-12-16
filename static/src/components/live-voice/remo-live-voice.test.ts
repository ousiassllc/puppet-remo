// <remo-live-voice> のテスト。サーバー（fetch）とマイクの取り込み（captureFactory）を偽物にして、送る順序・表示・後始末を確かめる。
// 待つのは until（アニメーションフレームごとの上限付きの条件待ち）だけで、固定時間の待ちは使わない。poll の間隔（setTimeout）は偽のタイマーで 1 つずつ進める。
import { fixture, html, expect } from "@open-wc/testing";
import { FakeTimers } from "../testing/fake-timers";
import { until } from "../testing/frames";
import { CaptureError, type Capture } from "./capture";
import { MAX_QUEUED_CHUNKS, POLL_INTERVAL_MS, type RemoLiveVoice } from "./remo-live-voice";
import "./remo-live-voice";

interface Call {
  url: string;
  method: string;
  body: BodyInit | null | undefined;
  contentType: string | null;
  keepalive: boolean | undefined;
}

// FakeServer は fetch の偽物。ルートごとに応答を返し、呼び出しを記録する。hold を置いた URL の応答は、release するまで返らない。
class FakeServer {
  readonly calls: Call[] = [];
  snapshot: Record<string, unknown> = { seq: 0, state: "listening", partial: "", heard: [], task_id: "", error: "", error_message: "" };
  startResponse: () => Response = () => Response.json({ id: "v1" });
  audioStatus = 204;
  pollStatus = 200;
  private holds: Array<() => void> = [];
  holdAudio = false;
  private original = window.fetch;

  install(): void {
    window.fetch = ((input: RequestInfo | URL, init?: RequestInit) => this.handle(String(input), init ?? {})) as typeof window.fetch;
  }

  restore(): void {
    window.fetch = this.original;
  }

  releaseAudio(): void {
    this.holds.shift()?.();
  }

  callsTo(method: string, suffix: string): Call[] {
    return this.calls.filter((c) => c.method === method && c.url.endsWith(suffix));
  }

  private async handle(url: string, init: RequestInit): Promise<Response> {
    const method = init.method ?? "GET";
    const headers = new Headers(init.headers);
    this.calls.push({ url, method, body: init.body, contentType: headers.get("Content-Type"), keepalive: init.keepalive });
    if (method === "POST" && url === "/live/voice") {
      return this.startResponse();
    }
    if (method === "POST" && url.endsWith("/audio")) {
      if (this.holdAudio) {
        await new Promise<void>((resolve) => this.holds.push(resolve));
      }
      return this.audioStatus === 204 ? new Response(null, { status: 204 }) : Response.json({ detail: "音声が大きすぎます" }, { status: this.audioStatus });
    }
    if (method === "GET") {
      return this.pollStatus === 200 ? Response.json(this.snapshot) : Response.json({ detail: "声の入力が見つかりません。" }, { status: this.pollStatus });
    }
    return new Response(null, { status: 204 });
  }
}

class FakeCapture implements Capture {
  stopped = false;
  emit: (chunk: Uint8Array<ArrayBuffer>) => void = () => undefined;
  async stop(): Promise<void> {
    this.stopped = true;
  }
}

interface Harness {
  el: RemoLiveVoice;
  server: FakeServer;
  capture: FakeCapture;
  timers: FakeTimers;
  captureStarts: number;
}

async function setup(options: { captureError?: CaptureError } = {}): Promise<Harness> {
  const server = new FakeServer();
  server.install();
  const timers = new FakeTimers();
  timers.install();
  const capture = new FakeCapture();
  const harness: Harness = { el: undefined as unknown as RemoLiveVoice, server, capture, timers, captureStarts: 0 };
  harness.el = await fixture<RemoLiveVoice>(html`<remo-live-voice start-url="/live/voice" mode="act"></remo-live-voice>`);
  harness.el.captureFactory = async (onChunk) => {
    harness.captureStarts++;
    if (options.captureError) {
      throw options.captureError;
    }
    capture.emit = onChunk;
    return capture;
  };
  return harness;
}

function toggle(el: RemoLiveVoice): HTMLButtonElement {
  const button = el.shadowRoot?.querySelector<HTMLButtonElement>("[data-voice-toggle]");
  if (!button) {
    throw new Error("no toggle button");
  }
  return button;
}

function text(el: RemoLiveVoice, selector: string): string {
  return el.shadowRoot?.querySelector(selector)?.textContent?.replace(/\s+/g, " ").trim() ?? "";
}

function chunk(...bytes: number[]): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(bytes);
}

describe("<remo-live-voice>", () => {
  let h: Harness;
  let radio: HTMLInputElement | null = null;

  afterEach(() => {
    h.timers.restore();
    h.server.restore();
    radio?.remove();
    radio = null;
  });

  it("starts a session with the mode picked on the page, then sends chunks one at a time in order", async () => {
    h = await setup();
    radio = document.createElement("input");
    radio.type = "radio";
    radio.name = "mode";
    radio.value = "guide";
    radio.checked = true;
    document.body.append(radio);

    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");

    const start = h.server.callsTo("POST", "/live/voice")[0];
    expect(String(start.body)).to.equal("mode=guide");
    expect(start.contentType).to.equal("application/x-www-form-urlencoded");

    h.server.holdAudio = true;
    h.capture.emit(chunk(1));
    h.capture.emit(chunk(2));
    h.capture.emit(chunk(3));
    await until(() => h.server.callsTo("POST", "/live/voice/v1/audio").length === 1, "first chunk posted");
    // 先頭の応答が返るまで、次は送らない（待ちながら順番に送る）。
    expect(h.server.callsTo("POST", "/live/voice/v1/audio")).to.have.length(1);
    h.server.releaseAudio();
    await until(() => h.server.callsTo("POST", "/live/voice/v1/audio").length === 2, "second chunk posted");
    h.server.releaseAudio();
    await until(() => h.server.callsTo("POST", "/live/voice/v1/audio").length === 3, "third chunk posted");
    h.server.releaseAudio();

    const posted = h.server.callsTo("POST", "/live/voice/v1/audio");
    expect(posted.map((c) => [...(c.body as Uint8Array)])).to.deep.equal([[1], [2], [3]]);
    expect(new Set(posted.map((c) => c.contentType))).to.deep.equal(new Set(["application/octet-stream"]));
  });

  it("falls back to the mode attribute when the page has no mode choice", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    expect(String(h.server.callsTo("POST", "/live/voice")[0].body)).to.equal("mode=act");
  });

  it("shows the partial transcript greyed and the heard lines, following the poll", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");

    h.server.snapshot = { seq: 1, state: "speaking", partial: "メモ帳を開", heard: ["こんにちは"], task_id: "", error: "", error_message: "" };
    expect(h.timers.pendingDelays).to.deep.equal([POLL_INTERVAL_MS]);
    h.timers.fireNext();
    await until(() => h.el.phase === "speaking", "speaking");
    await h.el.updateComplete;
    expect(text(h.el, "[data-voice-partial]")).to.equal("メモ帳を開");
    expect(text(h.el, "[data-voice-heard]")).to.equal("こんにちは");
    expect(text(h.el, "[data-voice-status]")).to.contain("話している");
    expect(toggle(h.el).getAttribute("aria-pressed")).to.equal("true");

    // 確定すると partial は消え、heard が増える。
    h.server.snapshot = { seq: 2, state: "listening", partial: "", heard: ["こんにちは", "メモ帳を開いて"], task_id: "T1", error: "", error_message: "" };
    await until(() => h.timers.pendingDelays.length > 0, "next poll scheduled");
    h.timers.fireNext();
    await until(() => h.el.heard.length === 2, "second heard line");
    await h.el.updateComplete;
    expect(h.el.shadowRoot?.querySelector("[data-voice-partial]")).to.equal(null);
    expect(h.el.shadowRoot?.querySelectorAll("[data-voice-heard] li")).to.have.length(2);
  });

  it("shows the server's reason and does not touch the microphone when the session cannot start", async () => {
    h = await setup();
    h.server.startResponse = () =>
      Response.json({ detail: "OpenAI の API キーを エージェント設定 で登録してください。", reason: "openai_key_missing" }, { status: 409 });
    toggle(h.el).click();
    await until(() => text(h.el, "[data-voice-notice]") !== "", "notice");
    expect(text(h.el, "[data-voice-notice]")).to.equal("OpenAI の API キーを エージェント設定 で登録してください。");
    expect(h.captureStarts).to.equal(0);
    expect(h.el.phase).to.equal("idle");
  });

  it("explains a denied microphone permission and closes the server session it had opened", async () => {
    h = await setup({ captureError: new CaptureError("denied") });
    toggle(h.el).click();
    await until(() => text(h.el, "[data-voice-notice]") !== "", "notice");
    expect(text(h.el, "[data-voice-notice]")).to.contain("マイクの使用が許可されていません");
    expect(h.el.phase).to.equal("idle");
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(1);
  });

  it("explains that the microphone API is missing", async () => {
    h = await setup({ captureError: new CaptureError("unsupported") });
    toggle(h.el).click();
    await until(() => text(h.el, "[data-voice-notice]") !== "", "notice");
    expect(text(h.el, "[data-voice-notice]")).to.contain("この画面ではマイクを使えません");
  });

  it("stops the microphone, drains what is queued, then deletes the session", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.holdAudio = true;
    h.capture.emit(chunk(9));
    await until(() => h.server.callsTo("POST", "/live/voice/v1/audio").length === 1, "chunk in flight");

    toggle(h.el).click();
    await until(() => h.capture.stopped, "capture stopped");
    // 送信中の音声が終わるまで、セッションは閉じない。
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(0);
    h.server.releaseAudio();
    await until(() => h.el.phase === "idle", "idle");
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(1);
  });

  it("stops by itself and says why when the server closes the session", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.snapshot = { seq: 5, state: "closed", partial: "", heard: ["あ"], task_id: "", error: "kill_switch", error_message: "キルスイッチが発動したため、声の入力を終えました。" };
    h.timers.fireNext();
    await until(() => h.el.phase === "idle", "idle");
    expect(h.capture.stopped).to.equal(true);
    expect(text(h.el, "[data-voice-notice]")).to.contain("キルスイッチ");
    // 聞こえた言葉は残す。
    await h.el.updateComplete;
    expect(text(h.el, "[data-voice-heard]")).to.equal("あ");
  });

  it("ends the session instead of dropping audio when the upload is rejected", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.audioStatus = 413;
    h.capture.emit(chunk(1));
    await until(() => h.el.phase === "idle", "idle after the rejected upload");
    expect(text(h.el, "[data-voice-notice]")).to.equal("音声が大きすぎます");
    expect(h.capture.stopped).to.equal(true);
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(1);
  });

  it("gives up when the upload falls too far behind instead of buffering without bound", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.holdAudio = true;
    for (let i = 0; i < MAX_QUEUED_CHUNKS + 2; i++) {
      h.capture.emit(chunk(i & 0xff));
    }
    await until(() => h.el.phase === "idle", "idle after overflow");
    expect(text(h.el, "[data-voice-notice]")).to.contain("通信が追いつかない");
    expect(h.capture.stopped).to.equal(true);
  });

  it("releases the microphone and the session when the element is removed from the page", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.el.remove();
    await until(() => h.capture.stopped && h.server.callsTo("DELETE", "/live/voice/v1").length === 1, "cleanup");
  });

  it("takes one last look at the session when an upload is refused, and shows why the server really closed it", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.audioStatus = 409;
    h.server.snapshot = { seq: 3, state: "closed", partial: "", heard: ["あ"], task_id: "", error: "idle_timeout", error_message: "音声が一定時間届かなかったため、声の入力を終えました。" };
    expect(h.server.callsTo("GET", "/live/voice/v1")).to.have.length(0);
    h.capture.emit(chunk(1));
    await until(() => h.el.phase === "idle", "idle after the refused upload");
    expect(h.server.callsTo("GET", "/live/voice/v1")).to.have.length(1);
    // 「声を送れませんでした」ではなく、サーバーが閉じた本当の理由が勝つ。閉じたセッションには DELETE を送らない。
    expect(text(h.el, "[data-voice-notice]")).to.equal("音声が一定時間届かなかったため、声の入力を終えました。");
    expect(h.capture.stopped).to.equal(true);
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(0);
    await h.el.updateComplete;
    expect(text(h.el, "[data-voice-heard]")).to.equal("あ");
  });

  it("explains that the session ended when the refused upload finds no session at all", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.audioStatus = 404;
    h.server.pollStatus = 404;
    h.capture.emit(chunk(1));
    await until(() => h.el.phase === "idle", "idle");
    expect(text(h.el, "[data-voice-notice]")).to.contain("声の入力は終わっています");
    expect(text(h.el, "[data-voice-notice]")).to.not.contain("session_ended");
  });

  it("falls back to the upload's own reason when the session is still open after a refused upload", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.audioStatus = 503;
    h.capture.emit(chunk(1));
    await until(() => h.el.phase === "idle", "idle");
    expect(h.server.callsTo("GET", "/live/voice/v1")).to.have.length(1);
    expect(text(h.el, "[data-voice-notice]")).to.equal("音声が大きすぎます");
    expect(h.server.callsTo("DELETE", "/live/voice/v1")).to.have.length(1);
  });

  it("treats a 404 on poll as an ended session with a generic message, without showing a raw code", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.server.pollStatus = 404;
    h.timers.fireNext();
    await until(() => h.el.phase === "idle", "idle");
    expect(h.capture.stopped).to.equal(true);
    expect(text(h.el, "[data-voice-notice]")).to.equal("声の入力は終わっています。もう一度押してください。");
    expect(h.timers.pendingDelays).to.deep.equal([]);
  });

  it("closes the server session with a keepalive DELETE when the page is being left", async () => {
    h = await setup();
    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    window.dispatchEvent(new Event("pagehide"));
    const deletes = h.server.callsTo("DELETE", "/live/voice/v1").filter((c) => c.keepalive);
    expect(deletes).to.have.length(1);
  });

  it("sends no DELETE on pagehide when no voice session is open, and stops listening once removed", async () => {
    h = await setup();
    window.dispatchEvent(new Event("pagehide"));
    // 前のテストの要素の後片付け（遅れて届く DELETE）が混ざるので、pagehide の DELETE（keepalive）だけを見る。
    expect(h.server.callsTo("DELETE", "/live/voice/v1").filter((c) => c.keepalive)).to.have.length(0);

    toggle(h.el).click();
    await until(() => h.el.phase === "listening", "listening");
    h.el.remove();
    await until(() => h.el.phase === "idle", "idle after removal");
    window.dispatchEvent(new Event("pagehide"));
    expect(h.server.callsTo("DELETE", "/live/voice/v1").filter((c) => c.keepalive)).to.have.length(0);
  });
});
