// Inisialisasi Swagger UI (berkas terpisah agar CSP tidak perlu 'unsafe-inline' untuk skrip).
window.ui = SwaggerUIBundle({
  url: "/openapi.yaml",
  dom_id: "#swagger-ui",
  deepLinking: true,
  persistAuthorization: true,
  tryItOutEnabled: true,
});
