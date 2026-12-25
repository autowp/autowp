// Keep the same key across retries while the destination and payload match.
export function submissionKey() {
  let previous: undefined | {body: string; id: string};
  return (payload: object) => {
    const body = JSON.stringify(payload);
    if (previous?.body !== body) previous = {body, id: crypto.randomUUID()};
    return previous.id;
  };
}
