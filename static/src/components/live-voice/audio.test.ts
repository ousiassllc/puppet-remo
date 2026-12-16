// 声の入力の音声の変換（audio.ts）のテスト。DOM・Web Audio は使わない。
import { expect } from "@open-wc/testing";
import { CHUNK_MS, LinearResampler, PcmChunker, TARGET_SAMPLE_RATE, chunkSamplesFor, floatToInt16, int16ToBytesLE } from "./audio";

describe("floatToInt16", () => {
  it("scales to the full 16-bit range and clamps values outside of -1..1", () => {
    const out = floatToInt16(Float32Array.from([0, 1, -1, 0.5, -0.5, 2, -2]));
    expect([...out]).to.deep.equal([0, 32767, -32768, 16384, -16384, 32767, -32768]);
  });

  it("turns NaN into silence instead of a wrong sample", () => {
    expect([...floatToInt16(Float32Array.from([Number.NaN, 0.25]))]).to.deep.equal([0, 8192]);
  });
});

describe("int16ToBytesLE", () => {
  it("writes little-endian bytes regardless of the platform", () => {
    const bytes = int16ToBytesLE(Int16Array.from([1, -2, 0x1234, -32768]));
    expect([...bytes]).to.deep.equal([0x01, 0x00, 0xfe, 0xff, 0x34, 0x12, 0x00, 0x80]);
  });
});

function ramp(length: number): Float32Array {
  return Float32Array.from({ length }, (_, i) => i / length);
}

describe("LinearResampler", () => {
  it("passes the input through when the rates match", () => {
    const input = ramp(10);
    expect(new LinearResampler(24000, 24000).process(input)).to.equal(input);
  });

  it("halves the length when going from 48 kHz to 24 kHz, taking every other sample", () => {
    const out = new LinearResampler(48000, 24000).process(Float32Array.from([0, 1, 2, 3, 4, 5, 6, 7]));
    // 位置 0, 2, 4, 6（最後のサンプル 7 は、次のブロックの先頭との補間に回す）
    expect([...out]).to.deep.equal([0, 2, 4, 6]);
  });

  it("interpolates linearly when upsampling from 12 kHz to 24 kHz", () => {
    const out = new LinearResampler(12000, 24000).process(Float32Array.from([0, 2, 4]));
    expect([...out]).to.deep.equal([0, 1, 2, 3]);
  });

  it("gives the same samples whether the stream arrives whole or in blocks (no gaps at the seams)", () => {
    const stream = Float32Array.from({ length: 1000 }, (_, i) => Math.sin(i / 7));
    const whole = new LinearResampler(44100, TARGET_SAMPLE_RATE).process(stream);

    const blocked = new LinearResampler(44100, TARGET_SAMPLE_RATE);
    const parts: number[] = [];
    for (let offset = 0; offset < stream.length; offset += 128) {
      parts.push(...blocked.process(stream.subarray(offset, offset + 128)));
    }
    // 最後のサンプルの補間は次のブロック待ちなので、出力の長さは 1 サンプル以内で揃う。比べるのは共通の部分。
    const shared = Math.min(whole.length, parts.length);
    expect(shared).to.be.greaterThan(500);
    expect(Math.abs(whole.length - parts.length)).to.be.at.most(1);
    for (let i = 0; i < shared; i++) {
      expect(parts[i]).to.be.closeTo(whole[i], 1e-6);
    }
  });

  it("rejects non-positive rates", () => {
    expect(() => new LinearResampler(0, 24000)).to.throw(RangeError);
    expect(() => new LinearResampler(48000, -1)).to.throw(RangeError);
  });
});

describe("PcmChunker", () => {
  it("emits fixed-size chunks and carries the remainder to the next push", () => {
    const chunker = new PcmChunker(4);
    expect(chunker.push(Int16Array.from([1, 2, 3]))).to.have.length(0);
    const chunks = chunker.push(Int16Array.from([4, 5, 6, 7, 8, 9]));
    expect(chunks).to.have.length(2);
    expect([...chunks[0]]).to.deep.equal([1, 0, 2, 0, 3, 0, 4, 0]);
    expect([...chunks[1]]).to.deep.equal([5, 0, 6, 0, 7, 0, 8, 0]);
    // 端数（9）は取りこぼさず、flush で返る。
    expect([...(chunker.flush() ?? [])]).to.deep.equal([9, 0]);
    expect(chunker.flush()).to.equal(null);
  });

  it("keeps every sample, in order, across arbitrary push sizes", () => {
    const chunker = new PcmChunker(5);
    const sent: number[] = [];
    const collect = (bytes: Uint8Array) => {
      const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
      for (let i = 0; i < bytes.length; i += 2) {
        sent.push(view.getInt16(i, true));
      }
    };
    let next = 0;
    for (const size of [1, 7, 3, 12, 2, 9]) {
      chunker.push(Int16Array.from({ length: size }, () => next++)).forEach(collect);
    }
    const rest = chunker.flush();
    if (rest) {
      collect(rest);
    }
    expect(sent).to.deep.equal(Array.from({ length: next }, (_, i) => i));
  });

  it("rejects a chunk size that is not a positive integer or exceeds the server limit", () => {
    expect(() => new PcmChunker(0)).to.throw(RangeError);
    expect(() => new PcmChunker(1.5)).to.throw(RangeError);
    expect(() => new PcmChunker((1 << 20) / 2 + 1)).to.throw(RangeError);
  });
});

describe("chunkSamplesFor", () => {
  it("is 2400 samples for the default 100 ms at 24 kHz", () => {
    expect(CHUNK_MS).to.equal(100);
    expect(chunkSamplesFor()).to.equal(2400);
    expect(chunkSamplesFor(50)).to.equal(1200);
  });
});
