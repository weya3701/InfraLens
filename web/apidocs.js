// Starts Swagger UI for /api/docs. Kept out of the page because the
// Content-Security-Policy forbids inline scripts.
window.ui = SwaggerUIBundle({
  url: "/api/openapi.yaml",
  dom_id: "#swagger-ui",
  deepLinking: true,
  // Never contact validator.swagger.io; the service must work offline.
  validatorUrl: null,
  // Keep API tokens out of localStorage: they live only in this tab.
  persistAuthorization: false,
  tryItOutEnabled: false,
  // Same-origin writes need the CSRF header the server checks.
  requestInterceptor: (req) => {
    if (req.method && req.method.toUpperCase() !== "GET") {
      req.headers["X-InfraLens"] = "1";
    }
    return req;
  },
});
