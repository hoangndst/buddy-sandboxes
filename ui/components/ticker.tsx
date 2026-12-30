// A number whose digits roll to their new value. Screen readers get the plain text.
export function Ticker({ value }: { value: string }) {
  const characters = [...value];
  return (
    <span className="ticker">
      <span className="sr-only">{value}</span>
      <span aria-hidden="true" className="ticker-row">
        {characters.map((character, index) => {
          // Count from the right, so a digit keeps its place when the number grows.
          const key = characters.length - index;
          if (!/\d/.test(character)) return <span key={key}>{character}</span>;
          return (
            <span key={key} className="ticker-digit">
              <span style={{ "--digit": character } as React.CSSProperties}>
                {[0, 1, 2, 3, 4, 5, 6, 7, 8, 9].map((digit) => <span key={digit}>{digit}</span>)}
              </span>
            </span>
          );
        })}
      </span>
    </span>
  );
}
