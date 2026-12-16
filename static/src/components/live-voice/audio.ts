// ライブ操作の声（<remo-live-voice>）の、音声の変換を担う純粋な関数（DOM・Web Audio に触れない。テストしやすいよう分けてある）。
// ホストの GUI は、マイクの音（Float32・端末の周波数）を 16bit PCM・24 kHz・モノラル・リトルエンディアンにして POST /live/voice/:id/audio へ送る
// （サーバーが OpenAI のリアルタイムの文字起こしへ中継する。docs の FR-LV09）。

// AudioWorklet のプロセッサの登録名（pcm-worklet.ts が登録し、capture.ts が AudioWorkletNode に使う）。
export const PCM_CAPTURE_PROCESSOR = "remo-pcm-capture";

// サーバーが受け取る音声の形式（OpenAI Realtime の pcm16）。
export const TARGET_SAMPLE_RATE = 24000;
// 1 回に送る音声の長さ（ミリ秒）。短すぎるとリクエストが多く、長すぎると文字が出るのが遅れる。
export const CHUNK_MS = 100;
// 1 回の送信の上限（サーバー側の上限と同じ 1 MiB）。CHUNK_MS の分は桁違いに小さいが、設定の誤りを早く見つけるために保つ。
export const MAX_CHUNK_BYTES = 1 << 20;

// floatToInt16 は -1〜1 の Float32 を 16bit の符号付き整数にする。範囲外は丸める（クリップ）。NaN は 0。
export function floatToInt16(samples: Float32Array): Int16Array {
  const out = new Int16Array(samples.length);
  for (let i = 0; i < samples.length; i++) {
    const s = samples[i];
    if (!(s === s)) {
      continue; // NaN
    }
    const clamped = s < -1 ? -1 : s > 1 ? 1 : s;
    out[i] = Math.round(clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff);
  }
  return out;
}

// int16ToBytesLE は 16bit のサンプルをリトルエンディアンのバイト列にする（端末のバイト順に依存しない）。
export function int16ToBytesLE(samples: Int16Array): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(samples.length * 2);
  const view = new DataView(out.buffer);
  for (let i = 0; i < samples.length; i++) {
    view.setInt16(i * 2, samples[i], true);
  }
  return out;
}

// LinearResampler は、続けて届く音声のブロックを線形補間で toRate に変える。ブロックの境目をまたいで、位置（小数）と直前の 1 サンプルを持ち越す
// （ブロックごとに独立に変換すると、つなぎ目で音が欠ける・ずれる）。fromRate と toRate が同じなら、入力をそのまま返す。
export class LinearResampler {
  private readonly step: number;
  private position = 0; // 次に出す出力のサンプルの、今のブロック上の位置（直前のブロックの最後のサンプルを -1 番とする）
  private last = 0; // 直前のブロックの最後のサンプル（位置 -1 の値。最初のブロックでは使われない）

  constructor(
    readonly fromRate: number,
    readonly toRate: number,
  ) {
    if (!(fromRate > 0) || !(toRate > 0)) {
      throw new RangeError("sample rates must be positive");
    }
    this.step = fromRate / toRate;
  }

  process(input: Float32Array): Float32Array {
    if (this.fromRate === this.toRate) {
      return input;
    }
    if (input.length === 0) {
      return new Float32Array(0);
    }
    const out: number[] = [];
    // 位置 p（-1 以上 input.length - 1 未満）の値は、p の整数部 i（i = -1 なら last）と i + 1 の補間。
    while (this.position < input.length - 1) {
      const i = Math.floor(this.position);
      const frac = this.position - i;
      const a = i < 0 ? this.last : input[i];
      const b = input[i + 1];
      out.push(a + (b - a) * frac);
      this.position += this.step;
    }
    this.position -= input.length;
    this.last = input[input.length - 1];
    return Float32Array.from(out);
  }
}

// PcmChunker は、16bit のサンプルをためて、chunkSamples ごとのバイト列（リトルエンディアン）にして返す。端数は次の push に持ち越し、
// flush で残りを返す（取りこぼさない。送信の順序は呼び出し側が守る）。
export class PcmChunker {
  private buffer = new Int16Array(0);

  constructor(readonly chunkSamples: number) {
    if (!Number.isInteger(chunkSamples) || chunkSamples <= 0 || chunkSamples * 2 > MAX_CHUNK_BYTES) {
      throw new RangeError("chunkSamples must be a positive integer within the chunk limit");
    }
  }

  push(samples: Int16Array): Uint8Array<ArrayBuffer>[] {
    const joined = new Int16Array(this.buffer.length + samples.length);
    joined.set(this.buffer, 0);
    joined.set(samples, this.buffer.length);
    const chunks: Uint8Array<ArrayBuffer>[] = [];
    let offset = 0;
    while (joined.length - offset >= this.chunkSamples) {
      chunks.push(int16ToBytesLE(joined.subarray(offset, offset + this.chunkSamples)));
      offset += this.chunkSamples;
    }
    this.buffer = joined.slice(offset);
    return chunks;
  }

  flush(): Uint8Array<ArrayBuffer> | null {
    if (this.buffer.length === 0) {
      return null;
    }
    const rest = int16ToBytesLE(this.buffer);
    this.buffer = new Int16Array(0);
    return rest;
  }
}

// chunkSamplesFor は ms ミリ秒分のサンプル数（24 kHz）。
export function chunkSamplesFor(ms: number = CHUNK_MS, rate: number = TARGET_SAMPLE_RATE): number {
  return Math.round((rate * ms) / 1000);
}
