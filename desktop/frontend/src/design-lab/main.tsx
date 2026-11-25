/*
 * Design lab entry (design-lab.html, dev server only; the production build has the single index.html
 * entry). It renders the title-row candidates that docs/desktop-2.0/DESIGN_DECISIONS.md compares, with
 * the production components and stylesheets; a candidate differs from the shipped design only by the
 * token overrides or lab styles it names. No bridge, no Core, no fixture pretending to be product data.
 *
 * ?theme=dark|light  ?plate=heights|tabs|modes|r2r3|activity (one plate; default all)
 */
import React from "react";
import ReactDOM from "react-dom/client";
import "../app-styles";
import "../components/app-shell/shell.css";
import { Lab, PLATES, type PlateId } from "./Lab";
import "./lab.css";

const params = new URLSearchParams(window.location.search);
document.documentElement.dataset.theme = params.get("theme") === "light" ? "light" : "dark";
const plate = params.get("plate");

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <Lab plates={PLATES.includes(plate as PlateId) ? [plate as PlateId] : PLATES} />
  </React.StrictMode>
);
