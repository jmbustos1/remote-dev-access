// Telaraña del hero: radios, anillos que cuelgan entre ellos y pulsos que viajan al centro.
const SPOKES = 14;
const RINGS = 7;
const R = 560;

function pt(i: number, r: number): [string, string] {
  const a = (i / SPOKES) * Math.PI * 2 + 0.2;
  return [(Math.cos(a) * r).toFixed(1), (Math.sin(a) * r).toFixed(1)];
}

// [radio, espera (s), duración (s)]
const PULSES: [number, number, number][] = [[1, 0, 7], [5, 2.2, 9], [8, 4.1, 8], [11, 1.3, 10]];

export default function SpiderWeb() {
  const spokes = Array.from({ length: SPOKES }, (_, i) => {
    const [x, y] = pt(i, R);
    return <path key={i} id={`sp${i}`} className="strand" d={`M0 0L${x} ${y}`} />;
  });
  const rings = Array.from({ length: RINGS }, (_, k0) => {
    const k = k0 + 1;
    const r = (k / RINGS) * R * (0.94 + 0.06 * Math.sin(k * 2.1));
    let d = "";
    for (let i = 0; i <= SPOKES; i++) {
      const [x, y] = pt(i, r);
      const [px, py] = pt(i - 0.5, r * 0.93);
      d += i === 0 ? `M${x} ${y}` : `Q${px} ${py} ${x} ${y}`;
    }
    return <path key={k} className="ring" d={d} />;
  });
  return (
    <svg className="web" viewBox="-600 -600 1200 1200" aria-hidden="true">
      {spokes}
      {rings}
      {PULSES.map(([i, begin, dur], n) => (
        <circle key={i} className={n % 2 ? "pulse b" : "pulse"} r="3">
          <animateMotion dur={`${dur}s`} begin={`${begin}s`} repeatCount="indefinite" keyPoints="1;0" keyTimes="0;1" calcMode="linear">
            <mpath href={`#sp${i}`} />
          </animateMotion>
        </circle>
      ))}
    </svg>
  );
}
