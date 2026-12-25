"use strict";

const docsBody = document.getElementById("docs-body");
const docsToc = document.getElementById("docs-toc");
const docsSearch = document.getElementById("docs-search");
let openApiSpec = null;

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function anchorId(prefix, value) {
  return `${prefix}-${value.replace(/[^a-zA-Z0-9_-]+/g, "-")}`;
}

function schemaType(schema) {
  if (!schema) return "—";
  if (schema.$ref) return schema.$ref.split("/").pop();
  if (schema.type === "array") return `${schemaType(schema.items)}[]`;
  if (schema.nullable) return `${schema.type || "object"} | null`;
  return schema.type || (schema.properties ? "object" : "—");
}

function makeTable(headers) {
  const table = el("table", "docs-table");
  const thead = el("thead");
  const row = el("tr");
  for (const header of headers) row.append(el("th", "", header));
  thead.append(row);
  table.append(thead, el("tbody"));
  return table;
}

function addRow(table, cells) {
  const row = el("tr");
  for (const cell of cells) {
    const td = el("td");
    if (cell && cell.nodeType) td.append(cell);
    else td.textContent = cell === undefined || cell === null ? "—" : String(cell);
    row.append(td);
  }
  table.querySelector("tbody").append(row);
}

function renderOperation(path, method, operation) {
  const id = anchorId("route", `${method}-${path}`);
  const section = el("article", "docs-operation searchable");
  section.id = id;
  section.dataset.search = `${method} ${path} ${operation.summary || ""} ${operation.description || ""}`.toLowerCase();
  const title = el("h2");
  title.append(el("span", "docs-method", method.toUpperCase()), document.createTextNode(path));
  section.append(title);
  if (operation.summary) section.append(el("p", "docs-description", operation.summary));
  if (operation.description) section.append(el("p", "docs-description", operation.description));

  const parameters = operation.parameters || [];
  if (parameters.length) {
    section.append(el("h3", "docs-section-title", "Parameters"));
    const table = makeTable(["Name", "In", "Type", "Description"]);
    for (const parameter of parameters) {
      const required = parameter.required ? " · required" : "";
      addRow(table, [parameter.name + required, parameter.in, schemaType(parameter.schema), parameter.description || parameter.schema?.description || ""]);
    }
    section.append(table);
  }
  section.append(el("h3", "docs-section-title", "Responses"));
  const responses = makeTable(["HTTP", "Type", "Description"]);
  for (const [status, response] of Object.entries(operation.responses || {})) {
    const content = response.content || {};
    const media = Object.keys(content)[0];
    addRow(responses, [status, media ? `${media}: ${schemaType(content[media].schema)}` : "empty", response.description || ""]);
  }
  section.append(responses);
  return { id, label: `${method.toUpperCase()} ${path}`, node: section };
}

function renderSchema(name, schema) {
  const id = anchorId("schema", name);
  const section = el("article", "docs-schema searchable");
  section.id = id;
  section.dataset.search = `${name} ${schema.description || ""} ${Object.keys(schema.properties || {}).join(" ")}`.toLowerCase();
  section.append(el("h2", "", name));
  if (schema.description) section.append(el("p", "docs-description", schema.description));
  const properties = schema.properties || {};
  const required = new Set(schema.required || []);
  const table = makeTable(["Field", "Type", "Description"]);
  for (const [field, definition] of Object.entries(properties)) {
    addRow(table, [field + (required.has(field) ? " · required" : ""), schemaType(definition), definition.description || ""]);
  }
  if (!Object.keys(properties).length) section.append(el("p", "docs-empty", `Type: ${schemaType(schema)}`));
  else section.append(table);
  return { id, label: `Schema ${name}`, node: section };
}

function render(spec) {
  docsBody.replaceChildren();
  docsToc.replaceChildren();
  const links = [];
  const paths = Object.entries(spec.paths || {}).sort(([a], [b]) => a.localeCompare(b));
  for (const [path, operations] of paths) {
    for (const [method, operation] of Object.entries(operations)) {
      if (!["get", "head", "post", "put", "patch", "delete"].includes(method)) continue;
      links.push(renderOperation(path, method, operation));
    }
  }
  for (const [name, schema] of Object.entries(spec.components?.schemas || {}).sort(([a], [b]) => a.localeCompare(b))) {
    links.push(renderSchema(name, schema));
  }
  for (const item of links) {
    docsBody.append(item.node);
    const link = el("a", "", item.label);
    link.href = `#${item.id}`;
    docsToc.append(link);
  }
}

function filterDocs() {
  const query = docsSearch.value.trim().toLowerCase();
  for (const section of docsBody.querySelectorAll(".searchable")) {
    section.hidden = Boolean(query) && !section.dataset.search.includes(query);
  }
}

async function loadDocs() {
  try {
    const response = await fetch("./api/v1/openapi.json", { headers: { Accept: "application/json" } });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    openApiSpec = await response.json();
    document.getElementById("api-version").textContent = `OpenAPI ${openApiSpec.openapi} · API ${openApiSpec.info?.version || "—"}`;
    render(openApiSpec);
  } catch (error) {
    docsBody.replaceChildren(el("p", "empty-state", `Failed to load OpenAPI: ${error.message}`));
    document.getElementById("api-version").textContent = "Specification unavailable";
  }
}

docsSearch.addEventListener("input", filterDocs);
loadDocs();
