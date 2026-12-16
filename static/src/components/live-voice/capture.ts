// マイクの音声の取り込み（getUserMedia → AudioContext → AudioWorklet）。取り込んだ音は audio.ts で 16bit PCM・24 kHz・モノラルにして、
// 100 ms ごとのチャンクとして onChunk に渡す。ブラウザの API に触れる部分だけをここに置き、変換は audio.ts（純粋な関数）に任せる。
import { CHUNK_MS, LinearResampler, PCM_CAPTURE_PROCESSOR, PcmChunker, TARGET_SAMPLE_RATE, chunkSamplesFor, floatToInt16 } from "./audio";

// ワークレットは同一オリジンの外部ファイル（CSP の script-src 'self'。blob:・インラインは使わない）。
export const WORKLET_URL = "/static/js/live-voice-worklet.js";

// CaptureFailure はマイクを使えない理由。unsupported = API が無い（http のページなど）、denied = 許可されなかった、
// no_device = マイクが無い、unavailable = それ以外（他のアプリが占有しているなど）。
export type CaptureFailure = "unsupported" | "denied" | "no_device" | "unavailable";

export class CaptureError extends Error {
  constructor(readonly failure: CaptureFailure) {
    super(`capture failed: ${failure}`);
    this.name = "CaptureError";
  }
}

export interface Capture {
  // stop は取り込みを止める（トラック・コンテキストを閉じる）。端数の音声は、閉じる前に onChunk へ渡す。
  stop(): Promise<void>;
}

// CaptureFactory は取り込みを始める関数（<remo-live-voice> に差し替えられる。テストは偽の音声を流す）。
export type CaptureFactory = (onChunk: (pcm: Uint8Array<ArrayBuffer>) => void) => Promise<Capture>;

function failureOf(error: unknown): CaptureFailure {
  const name = error instanceof DOMException ? error.name : "";
  switch (name) {
    case "NotAllowedError":
    case "SecurityError":
    case "PermissionDeniedError":
      return "denied";
    case "NotFoundError":
    case "OverconstrainedError":
    case "DevicesNotFoundError":
      return "no_device";
  }
  return "unavailable";
}

// openContext は 24 kHz の AudioContext を作る。ブラウザが sampleRate を受けない（作れない）ときは既定の周波数で作り、
// 呼び出し側が ctx.sampleRate から線形補間で 24 kHz にする。
function openContext(): AudioContext {
  try {
    return new AudioContext({ sampleRate: TARGET_SAMPLE_RATE });
  } catch {
    return new AudioContext();
  }
}

export const startCapture: CaptureFactory = async (onChunk) => {
  const devices = navigator.mediaDevices;
  if (!devices || typeof devices.getUserMedia !== "function" || typeof AudioWorkletNode === "undefined") {
    throw new CaptureError("unsupported");
  }
  let stream: MediaStream;
  try {
    stream = await devices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
  } catch (error) {
    throw new CaptureError(failureOf(error));
  }
  const release = () => stream.getTracks().forEach((track) => track.stop());
  let ctx: AudioContext | null = null;
  try {
    ctx = openContext();
    await ctx.audioWorklet.addModule(WORKLET_URL);
    const source = ctx.createMediaStreamSource(stream);
    const node = new AudioWorkletNode(ctx, PCM_CAPTURE_PROCESSOR, { numberOfInputs: 1, numberOfOutputs: 0, channelCount: 1 });
    const resampler = new LinearResampler(ctx.sampleRate, TARGET_SAMPLE_RATE);
    const chunker = new PcmChunker(chunkSamplesFor(CHUNK_MS));
    node.port.onmessage = (event: MessageEvent<Float32Array>) => {
      for (const chunk of chunker.push(floatToInt16(resampler.process(event.data)))) {
        onChunk(chunk);
      }
    };
    source.connect(node);
    // 文字起こしの開始は利用者の操作（ボタン）が起こすので、ふつうは running。止まっていれば再開する。
    if (ctx.state === "suspended") {
      await ctx.resume();
    }
    const opened = ctx;
    return {
      async stop() {
        node.port.onmessage = null;
        source.disconnect();
        node.disconnect();
        release();
        const rest = chunker.flush();
        if (rest) {
          onChunk(rest);
        }
        await opened.close();
      },
    };
  } catch (error) {
    release();
    await ctx?.close().catch(() => undefined);
    throw new CaptureError(failureOf(error));
  }
};
