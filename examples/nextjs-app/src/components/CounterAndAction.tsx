'use client';

import { useActionState, useState } from 'react';
import { submitServerEcho } from '../app/actions';

export function CounterAndAction() {
  const [count, setCount] = useState(0);
  const [echoResult, formAction] = useActionState(submitServerEcho, 'idle');

  const handleIncrement = () => {
    setCount((prev) => (prev < 10 ? prev + 1 : prev));
  };

  return (
    <section>
      <div>
        <button id="csr-btn" type="button" onClick={handleIncrement}>
          Increment CSR
        </button>
        <span id="csr-count">{count}</span>
      </div>

      <form action={formAction}>
        <input id="action-input" name="message" defaultValue="hello-next16" />
        <button id="action-submit" type="submit">
          Run Server Action
        </button>
        <output id="action-result">{echoResult}</output>
      </form>
    </section>
  );
}
