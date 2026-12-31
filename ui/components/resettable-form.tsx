"use client";

import { createContext, useCallback, useContext, useLayoutEffect, useReducer, useRef, type ComponentType } from "react";

const noop = () => undefined;
const SubmittedContext = createContext<() => void>(noop);

// Call the returned function after a successful submit that navigates away.
export function useFormSubmitted() {
  return useContext(SubmittedContext);
}

// Next keeps visited pages mounted. This gives a submitted form fresh state once its page is hidden,
// so returning to it starts clean. Drafts left without submitting are kept.
export function resettableForm<P extends object>(Form: ComponentType<P>) {
  function ResettableForm(props: P) {
    const [generation, reset] = useReducer((value: number) => value + 1, 0);
    const submitted = useRef(false);
    const markSubmitted = useCallback(() => { submitted.current = true; }, []);
    useLayoutEffect(() => () => {
      if (!submitted.current) return;
      submitted.current = false;
      reset();
    }, []);
    return (
      <SubmittedContext value={markSubmitted}>
        <Form key={generation} {...props} />
      </SubmittedContext>
    );
  }
  return ResettableForm;
}
