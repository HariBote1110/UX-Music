#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
python3 metadata_research/tools/run.py
python3 metadata_research/tools/duplication.py
python3 metadata_research/tools/supplement.py
python3 metadata_research/tools/numbering.py
python3 metadata_research/tools/deletion.py
python3 metadata_research/tools/size.py
python3 metadata_research/tools/report.py
python3 metadata_research/tools/validate.py
