// Minimal zero-dependency STORE ZIP builder for downloading the playground project.

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[i] = c >>> 0;
  }
  return table;
})();

function crc32(bytes: Uint8Array): number {
  let crc = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) {
    crc = CRC_TABLE[(crc ^ bytes[i]) & 0xff] ^ (crc >>> 8);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function sanitizeZipPath(raw: string): string {
  const norm = raw.replace(/\\/g, "/").replace(/^\/+/, "");
  if (!norm || norm.endsWith("/") || norm.includes("//") || /[\x00-\x1f\x7f]/.test(norm)) {
    throw new Error(`Unsafe ZIP entry path: ${raw}`);
  }
  for (const seg of norm.split("/")) {
    if (!seg || seg === "." || seg === "..") {
      throw new Error(`Unsafe ZIP entry path: ${raw}`);
    }
  }
  return norm;
}

export function buildZip(files: Record<string, string>): Blob {
  const encoder = new TextEncoder();
  const seen = new Set<string>();
  const entries = Object.entries(files)
    .map(([raw, content]): [string, string] => {
      const name = sanitizeZipPath(raw);
      if (seen.has(name)) throw new Error(`Duplicate ZIP entry path: ${name}`);
      seen.add(name);
      return [name, content];
    })
    .sort(([a], [b]) => a.localeCompare(b));
  const localParts: Uint8Array[] = [];
  const centralParts: Uint8Array[] = [];
  let offset = 0;

  for (const [name, content] of entries) {
    const nameBytes = encoder.encode(name);
    const dataBytes = encoder.encode(content);
    const sum = crc32(dataBytes);

    const local = new Uint8Array(30 + nameBytes.length);
    const lv = new DataView(local.buffer);
    lv.setUint32(0, 0x04034b50, true);
    lv.setUint16(4, 20, true);
    lv.setUint16(6, 0x0800, true); // UTF-8
    lv.setUint16(8, 0, true); // STORE
    lv.setUint32(14, sum, true);
    lv.setUint32(18, dataBytes.length, true);
    lv.setUint32(22, dataBytes.length, true);
    lv.setUint16(26, nameBytes.length, true);
    local.set(nameBytes, 30);

    const central = new Uint8Array(46 + nameBytes.length);
    const cv = new DataView(central.buffer);
    cv.setUint32(0, 0x02014b50, true);
    cv.setUint16(4, 20, true);
    cv.setUint16(6, 20, true);
    cv.setUint16(8, 0x0800, true);
    cv.setUint16(10, 0, true);
    cv.setUint32(16, sum, true);
    cv.setUint32(20, dataBytes.length, true);
    cv.setUint32(24, dataBytes.length, true);
    cv.setUint16(28, nameBytes.length, true);
    cv.setUint32(42, offset, true);
    central.set(nameBytes, 46);

    localParts.push(local, dataBytes);
    centralParts.push(central);
    offset += local.length + dataBytes.length;
  }

  let centralSize = 0;
  for (const c of centralParts) centralSize += c.length;

  const eocd = new Uint8Array(22);
  const ev = new DataView(eocd.buffer);
  ev.setUint32(0, 0x06054b50, true);
  ev.setUint16(8, entries.length, true);
  ev.setUint16(10, entries.length, true);
  ev.setUint32(12, centralSize, true);
  ev.setUint32(16, offset, true);

  return new Blob([...(localParts as BlobPart[]), ...(centralParts as BlobPart[]), eocd], {
    type: "application/zip",
  });
}
