import { Fragment } from "react";

export function EventMessage({ value }: { value?: string }) {
  if (!value) return null;
  return value.split(/([/\-])/).map((part, index) => (
    <Fragment key={`${part}-${index}`}>
      {part}
      {part === "/" || part === "-" ? <wbr /> : null}
    </Fragment>
  ));
}
