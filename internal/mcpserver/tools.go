package mcpserver

// prop describes one tool argument in the JSON schema.
type prop struct {
	Type string // string, integer, number, boolean, array, object, or "" (any)
	Desc string
}

// tool maps one MCP tool onto one REST API endpoint.
//
// Arguments named in Path ({name}) fill the URL, the ones listed in Query become query
// parameters, RawBody (if set) is sent as the raw text request body, and every other
// argument is sent as the JSON body.
type tool struct {
	Name     string
	Desc     string
	Method   string
	Path     string
	Props    map[string]prop
	Required []string
	Query    []string
	RawBody  string
	ReadOnly bool
	Destroys bool
}

var (
	partID    = prop{"integer", "Part id"}
	projectID = prop{"integer", "Project id"}
	itemID    = prop{"integer", "BOM line id"}
	binID     = prop{"integer", "Bin (drawer) id"}
	rackID    = prop{"integer", "Rack (container) id"}
)

// partFields are the editable part properties shared by create_part and update_part.
func partFields() map[string]prop {
	return map[string]prop{
		"name":                {"string", "Part name"},
		"description":         {"string", "Technical description"},
		"part_number":         {"string", "Manufacturer part number"},
		"manufacturer":        {"string", "Manufacturer"},
		"supplier":            {"string", "Supplier / shop"},
		"sourcing":            {"string", "Where the part comes from (order, seller, price paid...)"},
		"barcode_data":        {"string", "Barcode payload"},
		"unit_cost":           {"number", "Unit cost"},
		"reorder_level":       {"integer", "Reorder level"},
		"min_stock_threshold": {"integer", "Minimum stock threshold"},
		"tags":                {"array", "List of tag names (strings)"},
		"links":               {"array", "List of {label, url} objects"},
	}
}

func merge(a, b map[string]prop) map[string]prop {
	out := map[string]prop{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func tools() []tool {
	return []tool{
		// Parts
		{Name: "list_parts", Desc: "List inventory parts with stock totals. Filter by full-text query or tag.", Method: "GET", Path: "/parts", ReadOnly: true,
			Props: map[string]prop{"q": {"string", "Full-text search"}, "tag": {"string", "Tag name"}, "limit": {"integer", "Page size (default 50, max 500)"}, "offset": {"integer", "Offset"}},
			Query: []string{"q", "tag", "limit", "offset"}},
		{Name: "get_part", Desc: "Get one part with tags, links, documents and bin assignments.", Method: "GET", Path: "/parts/{part_id}", ReadOnly: true,
			Props: map[string]prop{"part_id": partID}, Required: []string{"part_id"}},
		{Name: "create_part", Desc: "Create a part.", Method: "POST", Path: "/parts",
			Props: partFields(), Required: []string{"name"}},
		{Name: "update_part", Desc: "Update a part. Omitted fields are kept.", Method: "PUT", Path: "/parts/{part_id}",
			Props: merge(partFields(), map[string]prop{"part_id": partID}), Required: []string{"part_id"}},
		{Name: "delete_part", Desc: "Delete a part.", Method: "DELETE", Path: "/parts/{part_id}", Destroys: true,
			Props: map[string]prop{"part_id": partID}, Required: []string{"part_id"}},
		{Name: "locate_part", Desc: "Light the drawers that hold a part.", Method: "POST", Path: "/parts/{part_id}/locate",
			Props: map[string]prop{"part_id": partID}, Required: []string{"part_id"}},
		{Name: "copy_part_image", Desc: "Give a part a copy of another part's image.", Method: "POST", Path: "/parts/{part_id}/image",
			Props:    map[string]prop{"part_id": partID, "copy_from_part_id": {"integer", "Part whose image is copied"}},
			Required: []string{"part_id", "copy_from_part_id"}},
		{Name: "delete_part_image", Desc: "Remove a part's image.", Method: "DELETE", Path: "/parts/{part_id}/image", Destroys: true,
			Props: map[string]prop{"part_id": partID}, Required: []string{"part_id"}},
		{Name: "low_stock", Desc: "Parts at or under their reorder level.", Method: "GET", Path: "/low-stock", ReadOnly: true,
			Props: map[string]prop{}},

		// Stock
		{Name: "assign_stock", Desc: "Put a quantity of a part into a drawer.", Method: "POST", Path: "/stock/assign",
			Props:    map[string]prop{"part_id": partID, "bin_id": binID, "quantity": {"integer", "Quantity to store"}},
			Required: []string{"part_id", "bin_id", "quantity"}},
		{Name: "adjust_stock", Desc: "Add (positive delta) or remove (negative delta) quantity on a stock assignment.", Method: "POST", Path: "/stock/{assignment_id}/adjust",
			Props:    map[string]prop{"assignment_id": {"integer", "Stock assignment id (see get_part)"}, "delta": {"integer", "Quantity change"}},
			Required: []string{"assignment_id", "delta"}},
		{Name: "parse_barcode", Desc: "Decode a supplier 1D/2D barcode into part number, supplier, quantity and order.", Method: "POST", Path: "/barcodes/parse", ReadOnly: true,
			Props: map[string]prop{"barcode": {"string", "Raw barcode text"}}, Required: []string{"barcode"}},

		// Racks, drawers, LEDs
		{Name: "list_racks", Desc: "List racks (containers) with their drawers.", Method: "GET", Path: "/containers", ReadOnly: true,
			Props: map[string]prop{}},
		{Name: "get_rack", Desc: "Get one rack with every drawer (position, spans, LED index).", Method: "GET", Path: "/containers/{rack_id}", ReadOnly: true,
			Props: map[string]prop{"rack_id": rackID}, Required: []string{"rack_id"}},
		{Name: "create_rack", Desc: "Create a rack with a grid of drawers.", Method: "POST", Path: "/containers",
			Props: map[string]prop{"name": {"string", "Rack name"}, "rows": {"integer", "Rows"}, "cols": {"integer", "Columns"},
				"bin_width": {"integer", "LEDs per drawer"}, "sections": {"array", "Optional list of {rows, cols} sections"}, "bin_names": {"array", "Optional drawer names"}},
			Required: []string{"name"}},
		{Name: "delete_rack", Desc: "Delete a rack and its drawers.", Method: "DELETE", Path: "/containers/{rack_id}", Destroys: true,
			Props: map[string]prop{"rack_id": rackID}, Required: []string{"rack_id"}},
		{Name: "update_bin", Desc: "Rename and/or resize a drawer (col_span, row_span). Overlaps are refused.", Method: "PATCH", Path: "/bins/{bin_id}",
			Props:    map[string]prop{"bin_id": binID, "name": {"string", "New name"}, "col_span": {"integer", "Width in cells"}, "row_span": {"integer", "Height in cells"}},
			Required: []string{"bin_id"}},
		{Name: "delete_bin", Desc: "Delete an empty drawer (refused while it holds stock).", Method: "DELETE", Path: "/bins/{bin_id}", Destroys: true,
			Props: map[string]prop{"bin_id": binID}, Required: []string{"bin_id"}},
		{Name: "list_controllers", Desc: "List WLED controllers.", Method: "GET", Path: "/controllers", ReadOnly: true,
			Props: map[string]prop{}},
		{Name: "locate_controller", Desc: "Light one drawer of a controller (bin_id, or the first configured drawer when omitted).", Method: "POST", Path: "/controllers/{controller_id}/locate",
			Props: map[string]prop{"controller_id": {"integer", "Controller id"}, "bin_id": binID}, Required: []string{"controller_id"}},
		{Name: "stop_locate", Desc: "Turn every light off.", Method: "POST", Path: "/hardware/stop-locate",
			Props: map[string]prop{}},

		// Projects
		{Name: "list_projects", Desc: "List projects with their BOM line count.", Method: "GET", Path: "/projects", ReadOnly: true,
			Props: map[string]prop{}},
		{Name: "get_project", Desc: "Get a project with its BOM, stock per line, shortages and buildable flag. boards evaluates N boards.", Method: "GET", Path: "/projects/{project_id}", ReadOnly: true,
			Props:    map[string]prop{"project_id": projectID, "boards": {"integer", "Number of boards to evaluate (default 1)"}},
			Required: []string{"project_id"}, Query: []string{"boards"}},
		{Name: "create_project", Desc: "Create a project.", Method: "POST", Path: "/projects",
			Props: map[string]prop{"name": {"string", "Project name"}, "description": {"string", "Description"},
				"status": {"string", "draft, active, completed or archived"}, "github_repo": {"string", "owner/repo or GitHub URL"}},
			Required: []string{"name"}},
		{Name: "update_project", Desc: "Update a project. Omitted fields are kept; an empty github_repo removes the link.", Method: "PATCH", Path: "/projects/{project_id}",
			Props: map[string]prop{"project_id": projectID, "name": {"string", "Project name"}, "description": {"string", "Description"},
				"status": {"string", "draft, active, completed or archived"}, "github_repo": {"string", "owner/repo or GitHub URL"}},
			Required: []string{"project_id"}},
		{Name: "delete_project", Desc: "Delete a project and its BOM.", Method: "DELETE", Path: "/projects/{project_id}", Destroys: true,
			Props: map[string]prop{"project_id": projectID}, Required: []string{"project_id"}},
		{Name: "locate_project", Desc: "Light every drawer needed by the project.", Method: "POST", Path: "/projects/{project_id}/locate",
			Props: map[string]prop{"project_id": projectID}, Required: []string{"project_id"}},
		{Name: "build_project", Desc: "Build N boards: deduct the whole BOM from stock atomically (refused with the shortages when stock is missing).", Method: "POST", Path: "/projects/{project_id}/build", Destroys: true,
			Props: map[string]prop{"project_id": projectID, "board_count": {"integer", "Number of boards"}}, Required: []string{"project_id", "board_count"}},

		// BOM
		{Name: "list_bom", Desc: "List a project's BOM lines with stock and drawer locations.", Method: "GET", Path: "/projects/{project_id}/bom", ReadOnly: true,
			Props: map[string]prop{"project_id": projectID}, Required: []string{"project_id"}},
		{Name: "add_bom_item", Desc: "Add a BOM line: give a part_id, or a designator / MPN / description.", Method: "POST", Path: "/projects/{project_id}/bom",
			Props: map[string]prop{"project_id": projectID, "part_id": partID, "designator": {"string", "Reference designators, e.g. R1,R2"},
				"mpn": {"string", "Manufacturer part number"}, "description": {"string", "Description"},
				"quantity_per_board": {"integer", "Quantity per board (default 1)"}, "notes": {"string", "Notes"}},
			Required: []string{"project_id"}},
		{Name: "update_bom_item", Desc: "Edit a BOM line. Omitted fields are kept; part_id null unlinks the inventory part.", Method: "PATCH", Path: "/projects/{project_id}/bom/{item_id}",
			Props: map[string]prop{"project_id": projectID, "item_id": itemID, "part_id": {"", "Inventory part id, or null to unlink"},
				"designator": {"string", "Reference designators"}, "mpn": {"string", "Manufacturer part number"}, "description": {"string", "Description"},
				"quantity_per_board": {"integer", "Quantity per board"}, "notes": {"string", "Notes"}},
			Required: []string{"project_id", "item_id"}},
		{Name: "delete_bom_item", Desc: "Remove a BOM line.", Method: "DELETE", Path: "/projects/{project_id}/bom/{item_id}", Destroys: true,
			Props: map[string]prop{"project_id": projectID, "item_id": itemID}, Required: []string{"project_id", "item_id"}},
		{Name: "import_bom_csv", Desc: "Import a CSV BOM (Designator, MPN, Quantity, Description columns...). Lines are matched against the inventory.", Method: "POST", Path: "/projects/{project_id}/bom/import",
			Props: map[string]prop{"project_id": projectID, "csv": {"string", "CSV text"}}, Required: []string{"project_id", "csv"}, RawBody: "csv"},
		{Name: "locate_bom_item", Desc: "Light the drawers of one BOM line.", Method: "POST", Path: "/projects/{project_id}/bom/{item_id}/locate",
			Props: map[string]prop{"project_id": projectID, "item_id": itemID}, Required: []string{"project_id", "item_id"}},
	}
}
