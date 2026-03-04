#!/bin/bash

# Configuration
US_URL="http://localhost:8081"
EU_URL="http://localhost:8082"
APAC_URL="http://localhost:8083"

echo "--- STEP 1: Creating a new incident in US region ---"
CREATE_RESP=$(curl -s -X POST $US_URL/incidents \
  -H "Content-Type: application/json" \
  -d '{"title": "Simulated Outage", "description": "Testing partition", "severity": "HIGH"}')

INCIDENT_ID=$(echo $CREATE_RESP | jq -r '.id')
echo "Created Incident ID: $INCIDENT_ID"
echo "Initial Vector Clock: $(echo $CREATE_RESP | jq -c '.vector_clock')"

echo "Waiting for replication to EU and APAC (5s)..."
sleep 6

echo "--- STEP 2: Verifying replication in EU ---"
curl -s $EU_URL/incidents/$INCIDENT_ID | jq -c '.'

echo "--- STEP 3: Simulating Network Partition (Pausing Replication) ---"
curl -s $US_URL/debug/pause > /dev/null
curl -s $EU_URL/debug/pause > /dev/null
echo "Replication paused in US and EU."

echo "--- STEP 4: Performing Concurrent Updates ---"
echo "Updating incident in US..."
US_UPDATE=$(curl -s -X PUT $US_URL/incidents/$INCIDENT_ID \
  -H "Content-Type: application/json" \
  -d "{\"status\": \"ACKNOWLEDGED\", \"vector_clock\": $(echo $CREATE_RESP | jq -c '.vector_clock')}")
echo "US New Vector Clock: $(echo $US_UPDATE | jq -c '.vector_clock')"

echo "Updating incident in EU..."
EU_UPDATE=$(curl -s -X PUT $EU_URL/incidents/$INCIDENT_ID \
  -H "Content-Type: application/json" \
  -d "{\"status\": \"INVESTIGATING\", \"vector_clock\": $(echo $CREATE_RESP | jq -c '.vector_clock')}")
echo "EU New Vector Clock: $(echo $EU_UPDATE | jq -c '.vector_clock')"

echo "--- STEP 5: Removing Partition (Resuming Replication) ---"
curl -s $US_URL/debug/resume > /dev/null
curl -s $EU_URL/debug/resume > /dev/null
echo "Replication resumed. Waiting for reconciliation (6s)..."
sleep 7

echo "--- STEP 6: Verifying Conflict Detection in EU ---"
CONFLICT_RESP=$(curl -s $EU_URL/incidents/$INCIDENT_ID)
IS_CONFLICT=$(echo $CONFLICT_RESP | jq -r '.version_conflict')

if [ "$IS_CONFLICT" == "true" ]; then
  echo "SUCCESS: Conflict detected!"
  echo "$CONFLICT_RESP" | jq '.'
else
  echo "FAILURE: Conflict NOT detected."
  echo "$CONFLICT_RESP" | jq '.'
  exit 1
fi

echo "--- STEP 7: Resolving Conflict ---"
curl -s -X POST $EU_URL/incidents/$INCIDENT_ID/resolve \
  -H "Content-Type: application/json" \
  -d '{"status": "RESOLVED", "assigned_team": "SRE-Global"}' | jq '.'

echo "Final state in EU:"
curl -s $EU_URL/incidents/$INCIDENT_ID | jq '.'
echo "Final state in US:"
curl -s $US_URL/incidents/$INCIDENT_ID | jq '.'
