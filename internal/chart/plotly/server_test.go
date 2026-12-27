package plotly

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func TestHandler_ShowsPurchaseAndSale(t *testing.T) {
	c := NewChart()
	c.OnPosition(broker.Position{Instrument: "TEST", Size: 3})
	response := httptest.NewRecorder()
	c.handler().ServeHTTP(response, httptest.NewRequest("GET", "/chart", nil))
	assert.EqualInt(t, 200, response.Code)
	assert.EqualStrings(t, "text/html", response.Header().Get("Content-Type"))
	assert.EqualInt(t, 1, strings.Count(response.Body.String(), `"Size":3,`))
	assert.EqualInt(t, 1, strings.Count(response.Body.String(), `"Size":-3,`))
}

func TestStart_FailsWithoutAFreePort(t *testing.T) {
	assert.ErrorIncludesMessage(t, "invalid port", NewChart(WithPort(-1)).Start())
}
