FROM python:3.12-slim
WORKDIR /app
EXPOSE 5000
CMD ["python", "-m", "worker"]
