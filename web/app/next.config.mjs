/** @type {import('next').NextConfig} */
const nextConfig = {
  // 100% estático: lo sirve el mismo origen que la API y va embebido en el binario Go.
  // Nada de servidor: sin route handlers, sin middleware, sin render dinámico.
  output: "export",
  images: { unoptimized: true },
  // Cada ruta sale como carpeta (login/index.html, desktop/index.html…).
  trailingSlash: true,
};

export default nextConfig;
