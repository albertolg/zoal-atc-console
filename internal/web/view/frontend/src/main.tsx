import {StrictMode} from "react";
import ReactDOM from "react-dom/client";

import {DashboardApp} from "./App";
import "leaflet/dist/leaflet.css";
import "./dashboard.css";

const rootElement = document.getElementById("root");

if (!rootElement) {
  throw new Error("dashboard root not found");
}

ReactDOM.createRoot(rootElement).render(
  <StrictMode>
    <DashboardApp />
  </StrictMode>,
);