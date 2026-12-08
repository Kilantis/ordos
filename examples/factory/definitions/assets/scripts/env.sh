# Sourced first by every job: tools on PATH, the intent and its branch.
chmod +x /work/kit/scripts/*
export PATH="/work/kit/scripts:$PATH"
# Intent elements are intent/rooms-12 for the board's ROOMS-12; its branch is intent/rooms-12.
INTENT=$(printf %s "$ORDOS_ELEMENT_ID" | tr a-z A-Z)
BRANCH="intent/$ORDOS_ELEMENT_ID"
export INTENT BRANCH
mkdir -p /work/context /work/result
. /work/kit/scripts/steps.sh
