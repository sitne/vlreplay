package livestate

import "math"

func (c *Classifier) DecodeViterbi(signals []Signal) []Result {
	n := len(signals)
	if n == 0 {
		return nil
	}

	emitLogs := make([][numStates]float64, n)
	for t := 0; t < n; t++ {
		emitLogs[t] = emissionLogProbs(signals[t], c.cfg.EmissionFloor)
	}

	dp := make([][numStates]float64, n)
	back := make([][numStates]int, n)
	for s := 0; s < numStates; s++ {
		dp[0][s] = c.logPrior[s] + emitLogs[0][s]
	}

	for t := 1; t < n; t++ {
		for s := 0; s < numStates; s++ {
			bestScore := math.Inf(-1)
			bestPrev := 0
			for prev := 0; prev < numStates; prev++ {
				score := dp[t-1][prev] + c.logTrans[prev][s]
				if score > bestScore {
					bestScore = score
					bestPrev = prev
				}
			}
			dp[t][s] = bestScore + emitLogs[t][s]
			back[t][s] = bestPrev
		}
	}

	path := make([]State, n)
	lastBest := 0
	for s := 1; s < numStates; s++ {
		if dp[n-1][s] > dp[n-1][lastBest] {
			lastBest = s
		}
	}
	path[n-1] = State(lastBest)
	for t := n - 2; t >= 0; t-- {
		path[t] = State(back[t+1][int(path[t+1])])
	}

	alpha := c.forwardLog(emitLogs)
	beta := c.backwardLog(emitLogs)

	results := make([]Result, n)
	for t := 0; t < n; t++ {
		var postLog [numStates]float64
		for s := 0; s < numStates; s++ {
			postLog[s] = alpha[t][s] + beta[t][s]
		}
		post := logSoftmax(postLog)
		transProb := c.prior[path[t]]
		if t > 0 {
			transProb = c.trans[path[t-1]][path[t]]
		}
		results[t] = Result{
			TMs:            signals[t].TMs,
			State:          path[t],
			Confidence:     post[path[t]],
			TransitionProb: transProb,
		}
	}
	return results
}

func (c *Classifier) forwardLog(emitLogs [][numStates]float64) [][numStates]float64 {
	n := len(emitLogs)
	alpha := make([][numStates]float64, n)
	for s := 0; s < numStates; s++ {
		alpha[0][s] = c.logPrior[s] + emitLogs[0][s]
	}
	for t := 1; t < n; t++ {
		for s := 0; s < numStates; s++ {
			var terms [numStates]float64
			for prev := 0; prev < numStates; prev++ {
				terms[prev] = alpha[t-1][prev] + c.logTrans[prev][s]
			}
			alpha[t][s] = logSumExp(terms) + emitLogs[t][s]
		}
	}
	return alpha
}

func (c *Classifier) backwardLog(emitLogs [][numStates]float64) [][numStates]float64 {
	n := len(emitLogs)
	beta := make([][numStates]float64, n)
	for t := n - 2; t >= 0; t-- {
		for s := 0; s < numStates; s++ {
			var terms [numStates]float64
			for next := 0; next < numStates; next++ {
				terms[next] = c.logTrans[s][next] + emitLogs[t+1][next] + beta[t+1][next]
			}
			beta[t][s] = logSumExp(terms)
		}
	}
	return beta
}

func logSumExp(vals [numStates]float64) float64 {
	maxV := vals[0]
	for i := 1; i < numStates; i++ {
		if vals[i] > maxV {
			maxV = vals[i]
		}
	}
	var sum float64
	for i := 0; i < numStates; i++ {
		sum += math.Exp(vals[i] - maxV)
	}
	return maxV + math.Log(sum)
}
