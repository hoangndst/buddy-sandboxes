export function IdentifierWrap({ value }: { value: string }) {
  const parts = value.split(/([_/])/);
  return (
    <span className="min-w-0 wrap-anywhere">
      {parts.map((part, index) =>
        part === "_" || part === "/" ? (
          <span key={index}>
            {part}
            <wbr />
          </span>
        ) : (
          <span key={index}>{part}</span>
        ),
      )}
    </span>
  );
}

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
