package pages

// APIEndpoint documents one REST endpoint under /api/v1.
type APIEndpoint struct {
	Method  string
	Path    string
	Scope   string // "public", "read" or "write"
	Summary string
	Body    string // optional example request body or notes
}

// APIGroup is a titled family of endpoints.
type APIGroup struct {
	Title     string
	Endpoints []APIEndpoint
}

// APIReference lists every endpoint of the JSON REST API. Keep it in sync with internal/api/router.go.
var APIReference = []APIGroup{
	{Title: "Health", Endpoints: []APIEndpoint{
		{"GET", "/health", "public", "Liveness probe and server version. No token required.", ""},
	}},
	{Title: "Parts", Endpoints: []APIEndpoint{
		{"GET", "/parts", "read", "List parts with stock totals. Filters: q (full-text), tag, limit, offset.", ""},
		{"POST", "/parts", "write", "Create a part (name required; tags and links accepted).", `{"name": "Resistor 10k", "part_number": "RC0805", "unit_cost": 0.02, "sourcing": "AliExpress order 123", "tags": ["resistor"], "links": [{"label": "Shop", "url": "https://..."}]}`},
		{"GET", "/parts/{id}", "read", "One part with its tags, links, documents and bin assignments.", ""},
		{"PUT", "/parts/{id}", "write", "Update a part. Omitted fields are kept.", `{"unit_cost": 0.03, "tags": ["resistor", "smd"]}`},
		{"DELETE", "/parts/{id}", "write", "Delete a part.", ""},
		{"POST", "/parts/{id}/locate", "read", "Light the bins that hold the part.", ""},
		{"POST", "/parts/{id}/image", "write", "Set the part image: multipart field \"image\", or JSON {\"copy_from_part_id\": N}.", ""},
		{"DELETE", "/parts/{id}/image", "write", "Remove the part image.", ""},
		{"GET", "/low-stock", "read", "Parts at or under their reorder level.", ""},
	}},
	{Title: "Stock", Endpoints: []APIEndpoint{
		{"POST", "/stock/assign", "write", "Put a quantity of a part in a bin.", `{"part_id": 12, "bin_id": 34, "quantity": 50}`},
		{"POST", "/stock/{assignmentID}/adjust", "write", "Add or remove quantity on an assignment (negative delta removes; never below zero).", `{"delta": -5}`},
		{"POST", "/barcodes/parse", "read", "Decode a supplier 1D/2D barcode into part number, supplier, quantity and order.", `{"barcode": "..."}`},
	}},
	{Title: "Racks, drawers and LEDs", Endpoints: []APIEndpoint{
		{"GET", "/containers", "read", "List racks (containers) with their bins.", ""},
		{"POST", "/containers", "write", "Create a rack, optionally with several sections or custom bin names.", `{"name": "Rack 3", "rows": 4, "cols": 4, "bin_width": 1}`},
		{"GET", "/containers/{id}", "read", "One rack with every bin (position, spans, LED index).", ""},
		{"DELETE", "/containers/{id}", "write", "Delete a rack and its bins.", ""},
		{"PATCH", "/bins/{id}", "write", "Rename and/or resize a bin (col_span, row_span). Overlaps return 409.", `{"name": "A1", "row_span": 2}`},
		{"DELETE", "/bins/{id}", "write", "Delete an empty bin (409 when it still holds stock).", ""},
		{"GET", "/controllers", "read", "List WLED controllers.", ""},
		{"POST", "/controllers/{id}/locate", "read", "Light one bin of a controller: the given bin_id, or the first configured bin when omitted.", `{"bin_id": 34}`},
		{"POST", "/hardware/stop-locate", "read", "Turn every light off.", ""},
	}},
	{Title: "Projects", Endpoints: []APIEndpoint{
		{"GET", "/projects", "read", "List projects with their BOM line count.", ""},
		{"POST", "/projects", "write", "Create a project. Status: draft, active, completed or archived.", `{"name": "Sensor board", "description": "v1", "status": "active", "github_repo": "owner/repo"}`},
		{"GET", "/projects/{id}", "read", "Project with its BOM, stock per line, shortages and buildable flag. ?boards=N evaluates N boards.", ""},
		{"PATCH", "/projects/{id}", "write", "Update a project. Omitted fields are kept; an empty github_repo removes the link.", `{"status": "completed"}`},
		{"DELETE", "/projects/{id}", "write", "Delete a project and its BOM.", ""},
		{"POST", "/projects/{id}/locate", "read", "Light every bin needed by the project.", ""},
		{"POST", "/projects/{id}/build", "write", "Build N boards: deduct the BOM from stock atomically (409 with the shortages when stock is missing).", `{"board_count": 2}`},
	}},
	{Title: "Bill of materials", Endpoints: []APIEndpoint{
		{"GET", "/projects/{id}/bom", "read", "BOM lines with stock and bin locations.", ""},
		{"POST", "/projects/{id}/bom", "write", "Add a BOM line. Give a part_id, or a designator / MPN / description.", `{"part_id": 12, "designator": "R1", "quantity_per_board": 4, "notes": "0805"}`},
		{"PATCH", "/projects/{id}/bom/{item_id}", "write", "Edit a BOM line. Omitted fields are kept; \"part_id\": null unlinks the inventory part.", `{"quantity_per_board": 6, "part_id": null}`},
		{"DELETE", "/projects/{id}/bom/{item_id}", "write", "Remove a BOM line.", ""},
		{"POST", "/projects/{id}/bom/import", "write", "Import a CSV BOM (raw text/csv body or multipart field \"file\"). Lines are matched against the inventory.", ""},
		{"POST", "/projects/{id}/bom/{item_id}/locate", "read", "Light the bins of one BOM line.", ""},
	}},
}
