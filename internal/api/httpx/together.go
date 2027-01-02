package httpx

import "sync"

// Together runs independent reads at the same time and returns the first
// error, in argument order. The database is a network trip away, so reads
// that do not need each other should not queue.
func Together(reads ...func() error) error {
	errs := make([]error, len(reads))
	var wg sync.WaitGroup
	for i, read := range reads[1:] {
		wg.Go(func() { errs[i+1] = read() })
	}
	errs[0] = reads[0]()
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
