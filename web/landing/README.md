# Landing de NetSpider

Next.js (app router) con exportación estática, igual que aetern.dev.

```bash
npm install
npm run dev          # http://localhost:3000
npm run build        # genera out/ (HTML estático para S3 + CloudFront)
```

- `app/page.tsx`: las secciones. `app/i18n.ts`: todos los textos, en español e inglés.
- `app/globals.css`: estilos (paleta, vidrio, movimiento). Tailwind 4 está disponible para utilidades.
- `app/terminal.tsx`, `spider-web.tsx`, `platforms.tsx`, `waitlist.tsx`: las piezas interactivas.
- Lista de espera: define `NEXT_PUBLIC_WAITLIST_URL` al compilar (la Lambda de formularios).
  Sin esa variable, el formulario avisa que no está conectado.
- `?lang=en` fuerza el idioma; `?still=1` muestra todo sin animaciones de entrada (para capturas).
