package extract

import (
	"encoding/json"
	"strings"
)

// A .excalidraw file is JSON: a scene of elements, each with a type. Only text
// elements carry words a reader would search for; shapes, points, arrows and
// app state carry none. Indexing the raw JSON instead would put "rectangle",
// "x", "seed" and every style key into the index, which finds nothing and
// pollutes everything.

// excalidrawFile is the slice of a drawing document the index reads.
type excalidrawFile struct {
	Elements []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"elements"`
}

// excalidrawText returns the labels of a drawing's text elements in document
// order, one per line. A drawing that will not parse has no text: the page is
// still served, it is just not findable by its labels.
func excalidrawText(data []byte) string {
	var doc excalidrawFile
	if err := json.Unmarshal(data, &doc); err != nil {
		return ""
	}
	labels := make([]string, 0, len(doc.Elements))
	for _, el := range doc.Elements {
		if el.Type == "text" && strings.TrimSpace(el.Text) != "" {
			labels = append(labels, el.Text)
		}
	}
	return strings.Join(labels, "\n")
}
