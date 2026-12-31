const encoder = new TextEncoder();
export function utf8Bytes(text: string) {
  return encoder.encode(text).length;
}
