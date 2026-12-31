const digits = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9];

// Digits roll to their value. Assistive tech and copied text get the plain number.
export function RollingNumber({ value }: { value: string }) {
  const characters = [...value];
  return (
    <span className="relative inline-block">
      <span className="absolute inset-0 overflow-hidden whitespace-nowrap text-transparent">{value}</span>
      <span aria-hidden="true" className="rolling-number">
        {characters.map((character, index) => {
          // Keyed from the right, so each place keeps its column when the number grows.
          const place = characters.length - index;
          if (!/\d/.test(character)) return <span key={place}>{character}</span>;
          return (
            <span key={place} className="rolling-digit">
              <span style={{ "--digit": character } as React.CSSProperties}>
                {digits.map((digit) => <span key={digit}>{digit}</span>)}
              </span>
            </span>
          );
        })}
      </span>
    </span>
  );
}
