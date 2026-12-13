from http import HTTPStatus
from typing import Any

import httpx2

from ... import errors
from ...client import AuthenticatedClient, Client
from ...models.answer_question_response_400 import AnswerQuestionResponse400
from ...models.answer_question_response_500 import AnswerQuestionResponse500
from ...models.answer_request import AnswerRequest
from ...models.answer_response import AnswerResponse
from ...types import UNSET, Response, Unset


def _get_kwargs(
    *,
    body: AnswerRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> dict[str, Any]:
    headers: dict[str, Any] = {}
    if not isinstance(x_memini_namespace, Unset):
        headers["X-Memini-Namespace"] = x_memini_namespace

    _kwargs: dict[str, Any] = {
        "method": "post",
        "url": "/v1/answer",
    }

    _kwargs["json"] = body.to_dict()

    headers["Content-Type"] = "application/json"

    _kwargs["headers"] = headers
    return _kwargs


def _parse_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse | None:
    if response.status_code == 200:
        response_200 = AnswerResponse.from_dict(response.json())

        return response_200

    if response.status_code == 400:
        response_400 = AnswerQuestionResponse400.from_dict(response.json())

        return response_400

    if response.status_code == 500:
        response_500 = AnswerQuestionResponse500.from_dict(response.json())

        return response_500

    if client.raise_on_unexpected_status:
        raise errors.UnexpectedStatus(response.status_code, response.content)
    else:
        return None


def _build_response(
    *, client: AuthenticatedClient | Client, response: httpx2.Response
) -> Response[AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse]:
    return Response(
        status_code=HTTPStatus(response.status_code),
        content=response.content,
        headers=response.headers,
        parsed=_parse_response(client=client, response=response),
    )


def sync_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: AnswerRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse]:
    """Recall memories and answer a question grounded on them (requires an LLM)

    Args:
        x_memini_namespace (str | Unset):
        body (AnswerRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = client.get_httpx_client().request(
        **kwargs,
    )

    return _build_response(client=client, response=response)


def sync(
    *,
    client: AuthenticatedClient | Client,
    body: AnswerRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse | None:
    """Recall memories and answer a question grounded on them (requires an LLM)

    Args:
        x_memini_namespace (str | Unset):
        body (AnswerRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse
    """

    return sync_detailed(
        client=client,
        body=body,
        x_memini_namespace=x_memini_namespace,
    ).parsed


async def asyncio_detailed(
    *,
    client: AuthenticatedClient | Client,
    body: AnswerRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> Response[AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse]:
    """Recall memories and answer a question grounded on them (requires an LLM)

    Args:
        x_memini_namespace (str | Unset):
        body (AnswerRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        Response[AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse]
    """

    kwargs = _get_kwargs(
        body=body,
        x_memini_namespace=x_memini_namespace,
    )

    response = await client.get_async_httpx_client().request(**kwargs)

    return _build_response(client=client, response=response)


async def asyncio(
    *,
    client: AuthenticatedClient | Client,
    body: AnswerRequest,
    x_memini_namespace: str | Unset = UNSET,
) -> AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse | None:
    """Recall memories and answer a question grounded on them (requires an LLM)

    Args:
        x_memini_namespace (str | Unset):
        body (AnswerRequest):

    Raises:
        errors.UnexpectedStatus: If the server returns an undocumented status code and Client.raise_on_unexpected_status is True.
        httpx2.TimeoutException: If the request takes longer than Client.timeout.

    Returns:
        AnswerQuestionResponse400 | AnswerQuestionResponse500 | AnswerResponse
    """

    return (
        await asyncio_detailed(
            client=client,
            body=body,
            x_memini_namespace=x_memini_namespace,
        )
    ).parsed
