package storagetest_test

import (
	"testing"

	"github.com/syahrulbhudif/kasane/internal/storage"
	"github.com/syahrulbhudif/kasane/internal/storage/fixture"
	"github.com/syahrulbhudif/kasane/internal/storage/storagetest"
)

// The same contract consumer runs against adapters with different
// capabilities. Optional behavior is asserted through Capabilities, never by
// branching on the adapter type.
func TestContract(t *testing.T) {
	cases := []struct {
		name string
		opts fixture.Options
	}{
		{
			name: "full capabilities",
			opts: fixture.Options{
				PageSize:     2,
				Capabilities: fixture.FullCapabilities(),
			},
		},
		{
			name: "minimal capabilities",
			opts: fixture.Options{
				PageSize:     1,
				Capabilities: fixture.MinimalCapabilities(),
			},
		},
		{
			name: "resumable without conditional update",
			opts: fixture.Options{
				PageSize:     3,
				Capabilities: storage.Capabilities{ResumableUpload: true},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storagetest.Run(t, fixture.New(tc.opts))
		})
	}
}
