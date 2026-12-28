export function SlashWrap({ value }: { value: string }) {
  const parts = value.split("/");
  return parts.map((part, index) => (
    <span key={index}>
      {index > 0 ? "/" : null}
      {part}
      {index < parts.length - 1 ? <wbr /> : null}
    </span>
  ));
}
