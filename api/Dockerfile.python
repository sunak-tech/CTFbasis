FROM python:3.12-slim

WORKDIR /app

# 依存ライブラリのインストール
COPY pyproject.toml ./
RUN pip install --no-cache-dir --upgrade pip && \
    pip install --no-cache-dir -e .

COPY app/ ./app/

# 非rootユーザー
RUN useradd -m -u 1000 api
USER api

EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
