// result-projector reads customer content locally from stdin and emits one
// structured result. Standard result envelopes can be piped to the receipts agent.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func project(kind string, input io.Reader) (aisecurity.ResultEnvelope, error) {
	var out aisecurity.ResultEnvelope
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(body) > limit {
		return out, errors.New("invalid or oversized input")
	}
	var eventID [16]byte
	if _, err = rand.Read(eventID[:]); err != nil {
		return out, errors.New("event ID unavailable")
	}
	result := aisecurity.Result{EventID: hex.EncodeToString(eventID[:]), ObservedAt: time.Now().UTC(), Stage: "completed", Kind: kind, Decision: "allow", Code: "processed", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded"}}
	switch kind {
	case "openapi_scan":
		scan, err := apisecurity.Analyze(body)
		if err != nil {
			return out, errors.New("invalid OpenAPI document")
		}
		result.CheckedCount = int64(len(scan.Operations))
		for _, op := range scan.Operations {
			if len(op.Findings) > 0 {
				result.MatchedCount++
			}
		}
		if scan.UnresolvedReferences > 0 {
			result.Decision = "unknown"
			result.Code = "incomplete"
			result.Execution.Outcome = "failed"
		}
	case "rule_calibration":
		var in collector.RuleCalibrationInput
		if err := decodeInput(body, &in); err != nil {
			return out, err
		}
		calibration, err := collector.CalibrateDiscoveryRule(in)
		if err != nil {
			return out, errors.New("invalid rule calibration input")
		}
		result.CheckedCount = int64(len(in.Samples))
		result.MatchedCount = int64(calibration.Matched)
		result.FailedCount = result.CheckedCount - int64(calibration.Scanned)
		if result.FailedCount > 0 {
			result.Decision = "unknown"
			result.Code = "incomplete"
			result.Execution.Outcome = "failed"
		}
	case "classification_training", "classification_evaluation":
		var in struct {
			MinScore float64                    `json:"minScore"`
			Examples []classificationml.Example `json:"examples"`
		}
		if err := decodeInput(body, &in); err != nil {
			return out, err
		}
		if in.MinScore == 0 {
			in.MinScore = .65
		}
		model, evaluation, err := classificationml.Train(in.Examples, in.MinScore)
		if err != nil {
			return out, errors.New("invalid training or evaluation set")
		}
		if kind == "classification_training" {
			result.CheckedCount = int64(model.TrainCount)
		} else {
			result.CheckedCount = int64(evaluation.Count)
			for category, predictions := range evaluation.Confusion {
				result.MatchedCount += int64(predictions[category])
			}
		}
	default:
		return out, errors.New("unsupported result kind")
	}
	if !result.Valid() {
		return out, errors.New("invalid result projection")
	}
	return aisecurity.ResultEnvelope{Version: 1, Result: result}, nil
}

func decodeInput(body []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil || d.Decode(&struct{}{}) != io.EOF {
		return errors.New("invalid local input")
	}
	return nil
}

func main() {
	kind := flag.String("kind", "", "openapi_scan, rule_calibration, classification_training, classification_evaluation, classification_model, classification_prediction, context_evaluation, component_inventory, transfer_domain, transfer_observation, browser_annotation, runtime_contract, openapi_contract or ai_regression_pack")
	signingFile := flag.String("component-seed-file", "", "private Ed25519 publisher seed file for local component inventory signing")
	modelDir := flag.String("model-dir", "", "private local artifact directory for classification_model and classification_prediction")
	assetID := flag.Int64("asset-id", 0, "workspace asset for browser_annotation")
	scanID := flag.Int64("scan-id", 0, "optional registered scan for browser_annotation")
	pageRef := flag.String("page-ref", "", "existing random page reference for browser_annotation retries")
	flag.Parse()
	var envelope any
	var err error
	if *kind == "transfer_domain" || *kind == "transfer_observation" {
		envelope, err = projectTransfer(*kind, os.Stdin, os.Getenv("SCARLET_TRANSFER_KEY_HEX"))
	} else if *kind == "component_inventory" {
		envelope, err = projectComponents(os.Stdin, *signingFile, os.Getenv("SCARLET_COMPONENT_KEY_HEX"))
	} else if *kind == "context_evaluation" {
		envelope, err = projectContext(os.Stdin, os.Getenv("SCARLET_CONTEXT_EVALUATION_KEY_HEX"))
	} else if *kind == "classification_prediction" {
		envelope, err = projectClassificationPrediction(os.Stdin, *modelDir, os.Getenv("SCARLET_CLASSIFICATION_MODEL_KEY_HEX"), os.Getenv("SCARLET_CLASSIFICATION_NODE_REF"))
	} else if *kind == "classification_model" {
		envelope, err = projectClassificationModel(os.Stdin, *modelDir, os.Getenv("SCARLET_CLASSIFICATION_MODEL_KEY_HEX"))
	} else if *kind == "ai_regression_pack" {
		envelope, err = projectRegressionPack(os.Stdin, os.Getenv("SCARLET_AI_PACK_PRIVACY_KEY"))
	} else if *kind == "openapi_contract" {
		envelope, err = projectContract(os.Stdin, os.Getenv("SCARLET_OTLP_PRIVACY_KEY"), true)
	} else if *kind == "runtime_contract" {
		envelope, err = projectRuntimeContract(os.Stdin, os.Getenv("SCARLET_OTLP_PRIVACY_KEY"))
	} else if *kind == "browser_annotation" {
		envelope, err = projectBrowserAnnotation(os.Stdin, *assetID, *scanID, *pageRef)
	} else {
		envelope, err = project(*kind, os.Stdin)
	}
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(envelope)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
