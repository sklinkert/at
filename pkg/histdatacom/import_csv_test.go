package histdatacom

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
)

func importFiles(t *testing.T, contents ...string) (ticks []tick.Tick) {
	t.Helper()
	var files []string
	for i, content := range contents {
		file := filepath.Join(t.TempDir(), string(rune('a'+i))+".csv")
		assert.NoError(t.Fatalf, os.WriteFile(file, []byte(content), 0o600))
		files = append(files, file)
	}
	received := make(chan tick.Tick, 100)
	ImportFromCSV("EURUSD", files, received)
	for currentTick := range received {
		ticks = append(ticks, currentTick)
	}
	return ticks
}

func TestImportFromCSV(t *testing.T) {
	ticks := importFiles(t,
		"20210104 000000123,1.22,1.23,0\n20210104 000001123,1.25,1.24,0\n",
		"20210105 000000123,1.30,1.31,0\n",
	)
	assert.EqualInt(t.Fatalf, 3, len(ticks))
	assert.EqualStrings(t, "EURUSD", ticks[0].Instrument)
	assert.EqualStrings(t, "2021-01-04 05:00:00", ticks[0].Datetime.UTC().Format(time.DateTime)) // the files use EST
	assert.EqualStrings(t, "1.22 1.23", ticks[0].Bid.String()+" "+ticks[0].Ask.String())
	assert.EqualStrings(t, "1.24 1.25", ticks[1].Bid.String()+" "+ticks[1].Ask.String()) // swapped in the file
	assert.EqualStrings(t, "1.3", ticks[2].Bid.String())
}

func TestImportFromCSV_SkipsBrokenLines(t *testing.T) {
	for name, line := range map[string]string{
		"missing column": "20210104 000000123,1.22,1.23",
		"too many":       "20210104 000000123,1.22,1.23,0,0",
		"empty time":     ",1.22,1.23,0",
		"short time":     "20,1.22,1.23,0",
		"wrong time":     "2021-01-04 00:00:00,1.22,1.23,0",
		"wrong bid":      "20210104 000000123,x,1.23,0",
		"wrong ask":      "20210104 000000123,1.22,x,0",
	} {
		t.Run(name, func(t *testing.T) {
			good := "20210104 000002123,1.22,1.23,0\n"
			assert.EqualInt(t, 2, len(importFiles(t, good+line+"\n"+good)))
		})
	}
}
