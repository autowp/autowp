export function validateComment(message: string) {
  const length = Array.from(message.trim()).length;
  if (!length) return {kind: 'required'};
  return length > 16384 ? {kind: 'tooLong'} : undefined;
}
