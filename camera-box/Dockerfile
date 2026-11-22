# The measuring environment for analyze.py: a current Python with OpenCV
# (AprilTags) and PlantCV. The Jetson's own Python 3.6 cannot install these.
FROM python:3.11-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends libgl1 libglib2.0-0 && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir --only-binary :all: plantcv "altair<6" opencv-contrib-python-headless requests
WORKDIR /app
