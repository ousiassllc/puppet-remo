// AudioWorklet のプロセッサ（<remo-live-voice> が audioWorklet.addModule で読み込む。esbuild の別のエントリで、同一オリジンの
// /static/js/live-voice-worklet.js として配信する。CSP は script-src 'self' のまま。インラインのコード・blob: は使わない）。
// マイクの入力（モノラルの 1 チャンネル目）の 128 フレームのブロックを、そのまま（コピーして）メインスレッドへ渡す。
// 変換（リサンプル・16bit 化・100 ms ごとのまとめ）は audio.ts がメインスレッドで行う。

// AudioWorkletGlobalScope の型（lib の DOM には無い）。
import { PCM_CAPTURE_PROCESSOR } from "./audio";

declare abstract class AudioWorkletProcessor {
  readonly port: MessagePort;
  abstract process(inputs: Float32Array[][], outputs: Float32Array[][], parameters: Record<string, Float32Array>): boolean;
}
declare function registerProcessor(name: string, processorCtor: new () => AudioWorkletProcessor): void;

class PcmCaptureProcessor extends AudioWorkletProcessor {
  process(inputs: Float32Array[][]): boolean {
    const channel = inputs[0]?.[0];
    if (channel && channel.length > 0) {
      // 入力のバッファは再利用されるので、コピーを渡す（所有権ごと移す）。
      const copy = channel.slice();
      this.port.postMessage(copy, [copy.buffer]);
    }
    return true;
  }
}

registerProcessor(PCM_CAPTURE_PROCESSOR, PcmCaptureProcessor);
