// randomId returns 32 random hex digits. Not crypto.randomUUID: it is missing
// when floatd is served over plain HTTP.
export const randomId = () =>
  Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(16).padStart(8, "0")).join("");
