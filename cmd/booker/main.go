package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"slacker/internal/api"
	"slacker/internal/slack"
	"slacker/internal/store"
)

func main() {
	ctx := context.Background()

	var (
		awsCfg aws.Config
		hasAWS bool
	)

	needsAWS := os.Getenv("INTERVIEWS_TABLE") != "" ||
		os.Getenv("SLACK_SIGNING_SECRET_SSM_PARAM") != "" ||
		os.Getenv("SLACK_BOT_TOKEN_SSM_PARAM") != "" ||
		os.Getenv("API_TOKEN_SSM_PARAM") != ""

	if needsAWS {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			log.Fatalf("load aws config: %v", err)
		}
		awsCfg = cfg
		hasAWS = true
	}

	var ssmClient *ssm.Client
	if hasAWS {
		ssmClient = ssm.NewFromConfig(awsCfg)
	}

	signingSecret := resolveSecret(ctx, ssmClient, "SLACK_SIGNING_SECRET", "SLACK_SIGNING_SECRET_SSM_PARAM")
	botToken := resolveSecret(ctx, ssmClient, "SLACK_BOT_TOKEN", "SLACK_BOT_TOKEN_SSM_PARAM")
	apiToken := resolveSecret(ctx, ssmClient, "API_TOKEN", "API_TOKEN_SSM_PARAM")
	teamID := os.Getenv("SLACK_TEAM_ID")

	var st store.Store
	interviewsTable := os.Getenv("INTERVIEWS_TABLE")
	outcomesTable := os.Getenv("OUTCOMES_TABLE")
	if interviewsTable != "" && outcomesTable != "" {
		ddb := dynamodb.NewFromConfig(awsCfg)
		st = store.NewDynamoStore(ddb, interviewsTable, outcomesTable)
		log.Printf("using DynamoDB store (interviews=%s, outcomes=%s)", interviewsTable, outcomesTable)
	} else {
		st = store.NewMemoryStore()
		log.Printf("using in-memory store (set INTERVIEWS_TABLE and OUTCOMES_TABLE for DynamoDB)")
	}

	var uploader slack.FileUploader
	if botToken != "" {
		uploader = slack.NewWebClient(botToken)
	}

	srv := api.NewServer(st, uploader, api.Config{
		SlackSigningSecret: signingSecret,
		SlackTeamID:        teamID,
		APIToken:           apiToken,
	})

	if os.Getenv("AWS_LAMBDA_FUNCTION_NAME") != "" {
		adapter := httpadapter.NewV2(srv)
		lambda.Start(adapter.ProxyWithContext)
		return
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("booker listening locally on :%s", port)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server: %v", err)
	}
}

// resolveSecret reads a value directly from envVar, or fetches and decrypts it from SSM Parameter Store
// if ssmParamEnvVar is set.
func resolveSecret(ctx context.Context, client *ssm.Client, envVar, ssmParamEnvVar string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	paramName := os.Getenv(ssmParamEnvVar)
	if paramName == "" || client == nil {
		return ""
	}
	out, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(paramName),
		WithDecryption: aws.Bool(true),
	})
	if err != nil {
		log.Fatalf("fetch SSM parameter %q: %v", paramName, err)
	}
	if out.Parameter == nil || out.Parameter.Value == nil {
		return ""
	}
	return *out.Parameter.Value
}
